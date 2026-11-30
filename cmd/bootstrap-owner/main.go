// Command bootstrap-owner membuat akun OWNER pertama. Password dibaca dari
// BOOTSTRAP_OWNER_PASSWORD agar tidak masuk riwayat shell sebagai argumen.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"time"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
)

func main() {
	username := flag.String("username", "", "username owner")
	name := flag.String("display-name", "", "nama tampilan")
	flag.Parse()
	password := os.Getenv("BOOTSTRAP_OWNER_PASSWORD")
	url := os.Getenv("DATABASE_URL")
	if *username == "" || *name == "" || password == "" || url == "" {
		log.Fatal("wajib: -username, -display-name, DATABASE_URL dan BOOTSTRAP_OWNER_PASSWORD")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := auth.BootstrapOwner(ctx, pool, *username, *name, password); err != nil {
		log.Fatal(err)
	}
	log.Print("owner dibuat")
}
