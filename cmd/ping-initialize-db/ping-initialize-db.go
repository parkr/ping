package main

import (
	"log"
	"os"

	"github.com/parkr/ping/v2/database"
)

func VerifySchema(connection string) error {
	db, err := database.Initialize(connection)
	if db != nil {
		defer db.Close()
	}
	return err
}

func main() {
	connection := os.Getenv("PING_DB")
	if err := VerifySchema(connection); err != nil {
		log.Fatalf("error setting up database: %+v", err)
	}
	log.Printf("database setup at %s", connection)
}
