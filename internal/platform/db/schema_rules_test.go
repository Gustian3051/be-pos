package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/testkit"
)

const system = `ARRAY['businesses','roles','permissions','role_permissions','schema_migrations']`

// Aturan yang harus dipenuhi setiap tabel, termasuk yang ditambahkan migrasi
// berikutnya. Setiap query mengembalikan pelanggarnya.
var schemaRules = map[string]string{
	"tabel tanpa RLS atau business_id wajib": `
		SELECT c.relname::text FROM pg_class c WHERE c.relkind IN ('r','p') AND c.relnamespace='public'::regnamespace
		AND NOT c.relname = ANY(` + system + `)
		AND (NOT c.relrowsecurity
		  OR NOT EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='business_id' AND a.attnotnull))`,

	// Tepat satu kebijakan permisif untuk semua perintah dengan syarat baku;
	// kebijakan tambahan apa pun melonggarkan pemisahan.
	"kebijakan bukan bentuk baku": `
		SELECT c.relname::text FROM pg_class c WHERE c.relkind IN ('r','p') AND c.relnamespace='public'::regnamespace
		AND (NOT c.relname = ANY(` + system + `) OR c.relname='businesses')
		AND (
		  (SELECT count(*) FROM pg_policy p WHERE p.polrelid=c.oid) <> 1
		  OR EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid=c.oid AND (
		       p.polcmd <> '*' OR NOT p.polpermissive OR p.polroles <> '{0}'
		       OR pg_get_expr(p.polqual,p.polrelid) IS DISTINCT FROM
		          CASE WHEN c.relname='businesses' THEN '(id = app_business_id())' ELSE '(business_id = app_business_id())' END
		       OR pg_get_expr(p.polwithcheck,p.polrelid) IS DISTINCT FROM pg_get_expr(p.polqual,p.polrelid))))`,

	// View milik pemilik skema melewati RLS kecuali security_invoker.
	"view tanpa security_invoker": `
		SELECT c.relname::text FROM pg_class c WHERE c.relkind IN ('v','m') AND c.relnamespace='public'::regnamespace
		AND (c.relkind='m' OR NOT coalesce(c.reloptions,'{}') @> ARRAY['security_invoker=true'])`,

	"foreign key antar tabel usaha tanpa business_id": `
		SELECT r.relname || '.' || c.conname FROM pg_constraint c
		JOIN pg_class r ON r.oid=c.conrelid JOIN pg_class p ON p.oid=c.confrelid
		WHERE c.contype='f' AND r.relnamespace='public'::regnamespace
		AND NOT r.relname = ANY(` + system + `) AND NOT p.relname = ANY(` + system + `)
		AND NOT EXISTS (SELECT 1 FROM unnest(c.conkey) k JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=k WHERE a.attname='business_id')`,

	// Nilai pilihan pengguna (teks) tanpa kolom uuid harus unik per usaha, agar
	// galat "sudah dipakai" tidak membocorkan data usaha lain. Pengecualian:
	// email (dipakai masuk, hanya diisi operator).
	"index unik teks lintas usaha": `
		SELECT i.relname::text FROM pg_index x
		JOIN pg_class i ON i.oid=x.indexrelid JOIN pg_class r ON r.oid=x.indrelid
		WHERE x.indisunique AND r.relnamespace='public'::regnamespace AND NOT r.relname = ANY(` + system + `)
		AND i.relname <> 'users_email_key' AND i.relname <> 'auth_sessions_token_hash_key'
		AND NOT EXISTS (SELECT 1 FROM unnest(x.indkey) k JOIN pg_attribute a ON a.attrelid=r.oid AND a.attnum=k
		                WHERE a.atttypid='uuid'::regtype)
		AND (x.indexprs IS NOT NULL OR EXISTS (SELECT 1 FROM unnest(x.indkey) k JOIN pg_attribute a ON a.attrelid=r.oid AND a.attnum=k
		                WHERE a.atttypid='text'::regtype))`,

	"index unik ganda": `
		SELECT string_agg(i.relname::text, ' = ') FROM pg_index x
		JOIN pg_class i ON i.oid=x.indexrelid JOIN pg_class r ON r.oid=x.indrelid
		WHERE x.indisunique AND x.indexprs IS NULL AND x.indpred IS NULL AND r.relnamespace='public'::regnamespace
		GROUP BY x.indrelid, (SELECT array_agg(k ORDER BY k) FROM unnest(x.indkey) k) HAVING count(*) > 1`,

	"pemilik tabel dipaksa RLS (migrasi data akan menjadi nol baris)": `
		SELECT relname::text FROM pg_class WHERE relnamespace='public'::regnamespace AND relforcerowsecurity`,

	"fungsi SECURITY DEFINER terbuka atau search_path longgar": `
		SELECT p.proname::text FROM pg_proc p WHERE p.pronamespace='public'::regnamespace AND p.prosecdef
		AND (has_function_privilege('public', p.oid, 'EXECUTE')
		  OR NOT EXISTS (SELECT 1 FROM unnest(p.proconfig) s WHERE s ~ '^search_path=.*pg_temp$'))`,

	"hak role runtime berlebih": `
		SELECT x FROM (VALUES
		  ('truncate', EXISTS (SELECT 1 FROM pg_class c WHERE c.relkind IN ('r','p') AND c.relnamespace='public'::regnamespace AND has_table_privilege('pos_app', c.oid, 'TRUNCATE'))),
		  ('buat objek', has_schema_privilege('pos_app','public','CREATE')),
		  ('ubah usaha', has_table_privilege('pos_app','businesses','INSERT,DELETE')
		                 OR has_column_privilege('pos_app','businesses','status','UPDATE')
		                 OR has_column_privilege('pos_app','businesses','code','UPDATE')),
		  ('ubah cabang', has_table_privilege('pos_app','outlets','INSERT,DELETE')),
		  ('tulis email', has_column_privilege('pos_app','users','email','UPDATE') OR has_column_privilege('pos_app','users','email','INSERT'))
		) v(x, bad) WHERE bad`,
}

func schemaProblems(t *testing.T, pool *pgxpool.Pool) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for name, query := range schemaRules {
		rows, err := pool.Query(context.Background(), query)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(found) > 0 {
			out[name] = found
		}
	}
	return out
}

func TestSchemaKeepsBusinessesApart(t *testing.T) {
	for name, found := range schemaProblems(t, testkit.NewDB(t)) {
		t.Errorf("%s: %v", name, found)
	}
}

// Pemeriksa diuji terhadap objek contoh yang sengaja salah, di database sekali
// pakai: pemeriksaan yang tidak pernah menemukan apa pun tidak berguna.
func TestSchemaRulesDetectBadObjects(t *testing.T) {
	pool := testkit.NewDB(t)
	if _, err := pool.Exec(context.Background(), `
		CREATE TABLE contoh_tanpa_rls (id int);
		CREATE TABLE contoh_longgar (business_id uuid NOT NULL, nama text UNIQUE);
		ALTER TABLE contoh_longgar ENABLE ROW LEVEL SECURITY;
		CREATE POLICY terbuka ON contoh_longgar USING (true) WITH CHECK (true);
		CREATE VIEW contoh_view AS SELECT 1 AS x;`); err != nil {
		t.Fatal(err)
	}
	problems := schemaProblems(t, pool)
	for rule, object := range map[string]string{
		"tabel tanpa RLS atau business_id wajib": "contoh_tanpa_rls",
		"kebijakan bukan bentuk baku":            "contoh_longgar",
		"view tanpa security_invoker":            "contoh_view",
		"index unik teks lintas usaha":           "contoh_longgar_nama_key",
	} {
		if !strings.Contains(strings.Join(problems[rule], " "), object) {
			t.Errorf("%s tidak menemukan %s: %v", rule, object, problems[rule])
		}
	}
}
