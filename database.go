package main

import (
	"database/sql"
	_ "modernc.org/sqlite"
	"os"
	"strings"
)

var db *sql.DB

func InitDB() error {
	if err := os.MkdirAll("data", 0755); err != nil {
		return err
	}

	var err error
	db, err = sql.Open("sqlite", "data/cards.db")
	if err != nil {
		return err
	}

	if err := db.Ping(); err != nil {
		return err
	}

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS cards (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			kind TEXT NOT NULL,
			icon TEXT NOT NULL,
			image_url TEXT,
			source TEXT,
			external_id TEXT,
			zone TEXT NOT NULL CHECK(zone IN ('deck', 'hand', 'field', 'discard')),
			created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return err
	}

	if err := addColumnIfMissing("cards", "image_url", "TEXT"); err != nil {
		return err
	}

	if err := addColumnIfMissing("cards", "source", "TEXT"); err != nil {
		return err
	}

	if err := addColumnIfMissing("cards", "external_id", "TEXT"); err != nil {
		return err
	}

	return nil
}

func addColumnIfMissing(table, column, definition string) error {
	_, err := db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition)
	if err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return err
	}
	return nil
}
