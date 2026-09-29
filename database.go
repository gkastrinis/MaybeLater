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
			zone TEXT NOT NULL CHECK(zone IN ('deck', 'hand', 'field', 'discard', 'frozen')),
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

	if err := ensureCardsSupportsFrozenZone(); err != nil {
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

func ensureCardsSupportsFrozenZone() error {
	var createSQL string
	err := db.QueryRow(`
		SELECT COALESCE(sql, '')
		FROM sqlite_master
		WHERE type = 'table' AND name = 'cards'
	`).Scan(&createSQL)
	if err != nil {
		return err
	}

	if strings.Contains(createSQL, "'frozen'") {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}

	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	_, err = tx.Exec(`
		CREATE TABLE cards_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			kind TEXT NOT NULL,
			icon TEXT NOT NULL,
			image_url TEXT,
			zone TEXT NOT NULL CHECK(zone IN ('deck', 'hand', 'field', 'discard', 'frozen')),
			created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return err
	}

	_, err = tx.Exec(`
		INSERT INTO cards_new(id, title, kind, icon, image_url, zone, created_at, updated_at)
		SELECT id, title, kind, icon, COALESCE(image_url, ''), zone, created_at, updated_at
		FROM cards
	`)
	if err != nil {
		return err
	}

	_, err = tx.Exec(`DROP TABLE cards`)
	if err != nil {
		return err
	}

	_, err = tx.Exec(`ALTER TABLE cards_new RENAME TO cards`)
	if err != nil {
		return err
	}

	err = tx.Commit()
	return err
}
