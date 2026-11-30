// Command business dipakai operator untuk mengelola usaha pelanggan.
// DATABASE_URL harus memakai role pemilik skema, karena perintah ini melihat
// semua usaha. Password lewat NEW_PASSWORD.
//
//	NEW_PASSWORD=... business create -name "Toko Maju" -email a@b.com -username bos -display-name "Bu Bos"
//	NEW_PASSWORD=... business reset-owner -code ABC234
//	business status -code ABC234 -set SUSPENDED
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/operator"
	"github.com/pos/backend/internal/platform/db"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("perintah: create, reset-owner, status")
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL wajib diisi (role pemilik skema)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	switch args[0] {
	case "create":
		return create(ctx, pool, args[1:])
	case "reset-owner", "status":
		return manage(ctx, pool, args[0], args[1:])
	}
	return fmt.Errorf("perintah tidak dikenal: %s", args[0])
}

func manage(ctx context.Context, pool *pgxpool.Pool, command string, args []string) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	code := flags.String("code", "", "kode toko")
	status := flags.String("set", "", "ACTIVE atau SUSPENDED")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if command == "status" {
		if err := operator.SetStatus(ctx, pool, *code, *status); err != nil {
			return err
		}
		log.Printf("usaha %s sekarang %s", *code, *status)
		return nil
	}
	if err := operator.ResetOwner(ctx, pool, *code, os.Getenv("NEW_PASSWORD")); err != nil {
		return err
	}
	log.Printf("pemilik usaha %s dipulihkan; semua sesinya dicabut", *code)
	return nil
}

func create(ctx context.Context, pool *pgxpool.Pool, args []string) error {
	flags := flag.NewFlagSet("create", flag.ContinueOnError)
	var in auth.NewBusiness
	flags.StringVar(&in.Name, "name", "", "nama usaha")
	flags.StringVar(&in.Email, "email", "", "email pemilik utama")
	flags.StringVar(&in.Username, "username", "", "username pemilik")
	flags.StringVar(&in.DisplayName, "display-name", "", "nama tampilan pemilik")
	if err := flags.Parse(args); err != nil {
		return err
	}
	// Password lewat environment agar tidak masuk riwayat shell.
	in.Password = os.Getenv("NEW_PASSWORD")
	created, err := auth.CreateBusiness(ctx, pool, in)
	if err != nil {
		return err
	}
	log.Printf("usaha dibuat. Kode toko: %s", created.Code)
	return nil
}
