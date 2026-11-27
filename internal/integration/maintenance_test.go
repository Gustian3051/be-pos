package integration

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/platform/maintenance"
)

func TestMaintenanceSweepRemovesOnlyExpiredRows(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	s.login(s.username, "sweep")
	e.exec(`INSERT INTO idempotency_keys(store_id,key,request_hash,status_code,created_at) VALUES
		($1,'selesai-lama','h',201,now()-interval '40 days'),($1,'macet-lama','h',NULL,now()-interval '40 days'),
		($1,'selesai-baru','h',201,now()-interval '20 days'),($1,'diproses','h',NULL,now())`, s.id)
	e.exec(`INSERT INTO refresh_tokens(user_id,device_id,token_hash,expires_at)
		SELECT u.id,d.id,'kedaluwarsa-'||u.id,now()-interval '2 days' FROM users u JOIN devices d ON d.store_id=u.store_id WHERE u.store_id=$1 LIMIT 1`, s.id)
	e.exec(`INSERT INTO sync_tombstones(store_id,entity,entity_id,deleted_at) VALUES
		($1,'products',gen_random_uuid(),now()-interval '200 days'),($1,'products',gen_random_uuid(),now()-interval '100 days')`, s.id)
	live := e.count(`SELECT count(*) FROM refresh_tokens t JOIN users u ON u.id=t.user_id WHERE u.store_id=$1 AND t.expires_at>now()`, s.id)

	if _, err := maintenance.Sweep(context.Background(), e.db); err != nil {
		t.Fatal(err)
	}
	equal(t, e.text(`SELECT string_agg(key,',' ORDER BY key) FROM idempotency_keys WHERE store_id=$1`, s.id), "diproses,selesai-baru", "kunci idempotensi")
	equal(t, e.count(`SELECT count(*) FROM refresh_tokens t JOIN users u ON u.id=t.user_id WHERE u.store_id=$1`, s.id), live, "hanya token kedaluwarsa dihapus")
	equal(t, e.count(`SELECT count(*) FROM sync_tombstones WHERE store_id=$1`, s.id), 1, "tombstone")
}

func TestMaintenanceRunStopsWithContext(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		maintenance.Run(ctx, e.db, slog.New(slog.NewTextHandler(io.Discard, nil)), 10*time.Millisecond)
	}()
	time.Sleep(60 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker tidak berhenti")
	}
}

func TestPullRejectsCursorOlderThanDeletionHistory(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	cursor := url.QueryEscape(time.Now().AddDate(0, 0, -200).UTC().Format(time.RFC3339Nano))
	r := e.do("GET", "/sync/pull?cursor="+cursor, s.owner, nil)
	status(t, r, http.StatusUnprocessableEntity, "kursor lebih tua dari riwayat penghapusan")
	equal(t, r.Code, "invalid_cursor", "kode")
	status(t, e.do("GET", "/sync/pull", s.owner, nil), http.StatusOK, "tarikan pertama")
	recent := url.QueryEscape(time.Now().AddDate(0, 0, -100).UTC().Format(time.RFC3339Nano))
	status(t, e.do("GET", "/sync/pull?cursor="+recent, s.owner, nil), http.StatusOK, "kursor 100 hari")
}

// Query paralel tidak boleh macet walau koneksi database sangat sedikit.
func TestParallelReadsSurviveSmallPool(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	cfg := e.db.Config()
	cfg.MaxConns, cfg.MinConns = 2, 0
	small, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(small.Close)
	limited := e.withPool(small)
	var requests []func() response
	for i := 0; i < 10; i++ {
		requests = append(requests,
			func() response { return limited.do("GET", "/sync/pull", s.owner, nil) },
			func() response { return limited.do("GET", "/reports/sales-summary", s.owner, nil) })
	}
	done := make(chan []response)
	go func() { done <- parallel(requests) }()
	select {
	case results := <-done:
		for _, r := range results {
			status(t, r, http.StatusOK, "pool kecil")
		}
	case <-time.After(60 * time.Second):
		t.Fatal("permintaan macet")
	}
}
