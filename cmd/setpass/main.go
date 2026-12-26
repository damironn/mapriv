// Command setpass updates a user's password directly in the SQLite database.
// Useful for resetting an admin account without a running server.
//
//	go run ./cmd/setpass -db data/mapriv.db -user admin -pass 'new-password'
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"mapriv/internal/store"
)

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func main() {
	db := flag.String("db", envOr("DB_PATH", "data/mapriv.db"), "SQLite database path")
	user := flag.String("user", envOr("ADMIN_USERNAME", "admin"), "username to update")
	pass := flag.String("pass", os.Getenv("ADMIN_PASSWORD"), "new password (defaults to $ADMIN_PASSWORD)")
	flag.Parse()

	if len(*pass) < 6 {
		log.Fatalf("password must be at least 6 characters")
	}
	st, err := store.Open(*db)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer st.Close()

	u, err := st.GetUserByUsername(*user)
	if err != nil {
		log.Fatalf("lookup: %v", err)
	}
	if u == nil {
		log.Fatalf("user %q not found", *user)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(*pass), bcrypt.DefaultCost)
	if err != nil {
		log.Fatalf("hash: %v", err)
	}
	u.PasswordHash = string(hash)
	if err := st.SaveUser(u); err != nil {
		log.Fatalf("save: %v", err)
	}
	fmt.Printf("password updated for %q (id %d)\n", u.Username, u.ID)
}
