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
			link_url TEXT NOT NULL DEFAULT '',
			zone TEXT NOT NULL CHECK(zone IN ('deck', 'hand', 'field', 'discard', 'frozen', 'blast')),
			pile_index INTEGER NOT NULL DEFAULT 0,
			is_thawed INTEGER NOT NULL DEFAULT 0 CHECK(is_thawed IN (0, 1)),
			is_dropped INTEGER NOT NULL DEFAULT 0 CHECK(is_dropped IN (0, 1))
		)
	`)
	if err != nil {
		return err
	}

	if err := ensureCardsSchema(); err != nil {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE cards ADD COLUMN is_missing INTEGER NOT NULL DEFAULT 0 CHECK(is_missing IN (0, 1))`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
			return err
		}
	}
	if _, err := db.Exec(`ALTER TABLE cards ADD COLUMN is_foil INTEGER NOT NULL DEFAULT 0 CHECK(is_foil IN (0, 1))`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
			return err
		}
	}

	if err := ensureAppSettingsSchema(); err != nil {
		return err
	}

	return nil
}

func ensureAppSettingsSchema() error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS app_settings (
			id INTEGER PRIMARY KEY CHECK(id = 1),
			draw_enabled INTEGER NOT NULL DEFAULT 0 CHECK(draw_enabled IN (0, 1)),
			shuffle_enabled INTEGER NOT NULL DEFAULT 0 CHECK(shuffle_enabled IN (0, 1))
		)
	`)
	if err != nil {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE app_settings ADD COLUMN hide_blast_cards INTEGER NOT NULL DEFAULT 0 CHECK(hide_blast_cards IN (0, 1))`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
			return err
		}
	}

	_, err = db.Exec(`
		INSERT INTO app_settings (id, draw_enabled, shuffle_enabled)
		VALUES (1, 0, 0)
		ON CONFLICT(id) DO NOTHING
	`)
	return err
}

func ensureCardsSchema() error {
	var createSQL string
	err := db.QueryRow(`
		SELECT COALESCE(sql, '')
		FROM sqlite_master
		WHERE type = 'table' AND name = 'cards'
	`).Scan(&createSQL)
	if err != nil {
		return err
	}

	hasImageURL, err := tableHasColumn("cards", "image_url")
	if err != nil {
		return err
	}
	hasPileIndex, err := tableHasColumn("cards", "pile_index")
	if err != nil {
		return err
	}
	hasIsThawed, err := tableHasColumn("cards", "is_thawed")
	if err != nil {
		return err
	}
	hasIsDropped, err := tableHasColumn("cards", "is_dropped")
	if err != nil {
		return err
	}
	hasLinkURL, err := tableHasColumn("cards", "link_url")
	if err != nil {
		return err
	}
	hasUpdatedAt, err := tableHasColumn("cards", "updated_at")
	if err != nil {
		return err
	}
	hasCreatedAt, err := tableHasColumn("cards", "created_at")
	if err != nil {
		return err
	}

	requiresMigration := strings.Contains(createSQL, "'continuous'") ||
		!strings.Contains(createSQL, "'frozen'") ||
		!strings.Contains(createSQL, "'blast'") ||
		!hasImageURL ||
		!hasLinkURL ||
		!hasPileIndex ||
		!hasIsThawed ||
		!hasIsDropped ||
		hasUpdatedAt ||
		hasCreatedAt
	if !requiresMigration {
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
			link_url TEXT NOT NULL DEFAULT '',
			zone TEXT NOT NULL CHECK(zone IN ('deck', 'hand', 'field', 'discard', 'frozen', 'blast')),
			pile_index INTEGER NOT NULL DEFAULT 0,
			is_thawed INTEGER NOT NULL DEFAULT 0 CHECK(is_thawed IN (0, 1)),
			is_dropped INTEGER NOT NULL DEFAULT 0 CHECK(is_dropped IN (0, 1))
		)
	`)
	if err != nil {
		return err
	}

	orderExpr := "id ASC"
	if hasPileIndex {
		orderExpr = "pile_index ASC, id ASC"
	} else if hasUpdatedAt {
		orderExpr = "updated_at ASC, id ASC"
	}

	insertSQL := `
		WITH ordered_cards AS (
			SELECT
				id,
				title,
				kind,
				icon,
				COALESCE(image_url, '') AS image_url,
				` + linkExprForMigration(hasLinkURL) + ` AS link_url,
				CASE WHEN zone = 'continuous' THEN 'deck' ELSE zone END AS normalized_zone,
				` + thawedExprForMigration(hasIsThawed) + ` AS normalized_thawed,
				` + droppedExprForMigration(hasIsDropped) + ` AS normalized_dropped,
				ROW_NUMBER() OVER (
					PARTITION BY CASE WHEN zone = 'continuous' THEN 'deck' ELSE zone END
					ORDER BY ` + orderExpr + `
				) AS normalized_index
			FROM cards
			WHERE zone IN ('deck', 'hand', 'field', 'discard', 'frozen', 'blast', 'continuous')
		)
		INSERT INTO cards_new(id, title, kind, icon, image_url, link_url, zone, pile_index, is_thawed, is_dropped)
		SELECT id, title, kind, icon, image_url, link_url, normalized_zone, normalized_index, normalized_thawed, normalized_dropped
		FROM ordered_cards
	`

	_, err = tx.Exec(insertSQL)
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

func droppedExprForMigration(hasIsDropped bool) string {
	if hasIsDropped {
		return "COALESCE(is_dropped, 0)"
	}
	return "0"
}

func thawedExprForMigration(hasIsThawed bool) string {
	if hasIsThawed {
		return "COALESCE(is_thawed, 0)"
	}
	return "0"
}

func linkExprForMigration(hasLinkURL bool) string {
	if hasLinkURL {
		return "COALESCE(link_url, '')"
	}
	return "''"
}

func tableHasColumn(table, column string) (bool, error) {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultV   sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultV, &primaryKey); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}

	if err := rows.Err(); err != nil {
		return false, err
	}

	return false, nil
}
