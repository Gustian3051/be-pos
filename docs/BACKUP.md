# Backup dan Pemulihan

Target MVP adalah RPO maksimum 24 jam dan RTO maksimum 8 jam. Jalankan `scripts/backup.sh` minimal sekali sehari melalui cron atau scheduler infrastruktur.

```bash
DATABASE_URL='postgres://...' BACKUP_DIR=/secure/backups ./scripts/backup.sh
```

Uji pemulihan secara berkala pada database terpisah:

```bash
DATABASE_URL='postgres://.../warungkasir_restore_test' ./scripts/restore.sh /secure/backups/warungkasir-YYYYMMDDTHHMMSSZ.dump
```

Backup harus disimpan terenkripsi pada storage terpisah, dibatasi aksesnya, dimonitor keberhasilannya, dan memiliki salinan di lokasi berbeda. Jangan menguji restore dengan menimpa database produksi.

