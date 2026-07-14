BEGIN;

-- Login tidak meminta identitas toko, sehingga username harus unik secara global.
CREATE UNIQUE INDEX IF NOT EXISTS users_username_global_ci_unique
  ON users (lower(username));

INSERT INTO schema_migrations(version)
VALUES ('003_global_username_login')
ON CONFLICT (version) DO NOTHING;

COMMIT;
