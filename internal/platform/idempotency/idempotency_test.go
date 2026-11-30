package idempotency_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/idempotency"
	"github.com/pos/backend/internal/testkit"
)

func setup(t *testing.T) (*testkit.App, idempotency.Request) {
	a := testkit.NewApp(t)
	actor, _ := a.CreateUser("OWNER")
	return a, idempotency.Request{ActorID: actor, Operation: "uji", Key: "key-uji-0000000001", Hash: []byte("h1")}
}

func ok(calls *atomic.Int32) func(pgx.Tx) (idempotency.Result, error) {
	return func(pgx.Tx) (idempotency.Result, error) {
		n := calls.Add(1)
		return idempotency.Result{Status: 201, Body: map[string]any{"call": n}}, nil
	}
}

func TestReplayReturnsStoredResponse(t *testing.T) {
	a, req := setup(t)
	ctx := context.Background()
	var calls atomic.Int32
	s1, b1, err1 := idempotency.Run(ctx, a.Pool, req, ok(&calls))
	s2, b2, err2 := idempotency.Run(ctx, a.Pool, req, ok(&calls))
	if err1 != nil || err2 != nil || s1 != 201 || s2 != 201 || string(b1) != string(b2) || calls.Load() != 1 {
		t.Fatalf("%d %s %v | %d %s %v | calls=%d", s1, b1, err1, s2, b2, err2, calls.Load())
	}
	if string(b1) != `{"data":{"call":1}}` {
		t.Fatalf("body %s", b1)
	}
	req.Hash = []byte("h2")
	_, _, err := idempotency.Run(ctx, a.Pool, req, ok(&calls))
	var e *httpx.Error
	if !errors.As(err, &e) || e.Code != "IDEMPOTENCY_CONFLICT" || e.Status != 409 {
		t.Fatalf("body beda: %v", err)
	}
}

func TestConcurrentSameKeyWaitsForFirst(t *testing.T) {
	a, req := setup(t)
	ctx := context.Background()
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	bodies := make([]string, 2)
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, body, err := idempotency.Run(ctx, a.Pool, req, func(tx pgx.Tx) (idempotency.Result, error) {
			close(started)
			<-release
			return ok(&calls)(tx)
		})
		bodies[0], errs[0] = string(body), err
	}()
	<-started
	go func() {
		defer wg.Done()
		_, body, err := idempotency.Run(ctx, a.Pool, req, ok(&calls))
		bodies[1], errs[1] = string(body), err
	}()
	time.Sleep(200 * time.Millisecond) // biarkan request kedua menunggu klaim
	close(release)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || bodies[0] != bodies[1] || calls.Load() != 1 {
		t.Fatalf("%v %v %q %q calls=%d", errs[0], errs[1], bodies[0], bodies[1], calls.Load())
	}
}

func TestFailureLeavesNoClaim(t *testing.T) {
	a, req := setup(t)
	ctx := context.Background()
	boom := errors.New("gagal")
	if _, _, err := idempotency.Run(ctx, a.Pool, req, func(tx pgx.Tx) (idempotency.Result, error) {
		_, _ = tx.Exec(ctx, `INSERT INTO registers(id,code,name) VALUES($1,'X','X')`, uuid.New())
		return idempotency.Result{}, boom
	}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	var keys, registers int
	if err := a.Owner.QueryRow(ctx, `SELECT (SELECT count(*) FROM idempotency_keys),(SELECT count(*) FROM registers)`).Scan(&keys, &registers); err != nil || keys != 0 || registers != 0 {
		t.Fatalf("keys=%d registers=%d %v", keys, registers, err)
	}
	var calls atomic.Int32
	if _, _, err := idempotency.Run(ctx, a.Pool, req, ok(&calls)); err != nil || calls.Load() != 1 {
		t.Fatalf("retry: %v", err)
	}
}
