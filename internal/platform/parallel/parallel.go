// Package parallel menjalankan beberapa pekerjaan baca secara bersamaan.
//
// Hanya untuk query yang berdiri sendiri pada pool. Jangan dipakai di dalam
// satu transaksi: koneksinya tidak aman dipakai beberapa goroutine.
package parallel

import (
	"context"
	"fmt"
	"runtime/debug"

	"golang.org/x/sync/errgroup"
)

// Run menjalankan tasks dengan paling banyak limit sekaligus dan menunggu
// semuanya. Galat pertama membatalkan ctx pekerjaan lain. Panic diubah menjadi
// galat, karena di goroutine terpisah ia akan mematikan seluruh server.
func Run(ctx context.Context, limit int, tasks ...func(context.Context) error) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(limit)
	for _, task := range tasks {
		group.Go(func() (err error) {
			defer func() {
				if recovered := recover(); recovered != nil {
					err = fmt.Errorf("panic: %v\n%s", recovered, debug.Stack())
				}
			}()
			// Pekerjaan yang belum mulai tidak perlu dijalankan setelah gagal.
			if err = groupCtx.Err(); err != nil {
				return err
			}
			return task(groupCtx)
		})
	}
	return group.Wait()
}
