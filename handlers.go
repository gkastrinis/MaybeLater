package main

import (
	"database/sql"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

var (
	indexTemplate            = template.Must(template.ParseFiles("templates/index.html"))
	boardTemplate            = template.Must(template.ParseFiles("templates/board.html"))
	newCardModalTemplate     = template.Must(template.ParseFiles("templates/new_card_modal.html"))
	deckInspectorTemplate    = template.Must(template.ParseFiles("templates/deck_inspector.html"))
	discardInspectorTemplate = template.Must(template.ParseFiles("templates/discard_inspector.html"))
	freezeInspectorTemplate  = template.Must(template.ParseFiles("templates/freeze_inspector.html"))
)

const (
	handLimit  = 5
	fieldLimit = 3
)

func Home(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := indexTemplate.Execute(w, nil); err != nil {
		log.Printf("render index: %v", err)
	}
}

func CardsBoard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	renderBoard(w)
}

func renderBoard(w http.ResponseWriter) {
	data, err := loadBoardData()
	if err != nil {
		http.Error(w, "Failed to load cards", http.StatusInternalServerError)
		log.Printf("load board: %v", err)
		return
	}

	if err := boardTemplate.Execute(w, data); err != nil {
		log.Printf("render board: %v", err)
	}
}

func NewCardModal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if r.URL.Query().Get("close") == "1" {
		return
	}

	handCount, err := countCardsInZone(ZoneHand)
	if err != nil {
		http.Error(w, "Failed to evaluate hand size", http.StatusInternalServerError)
		return
	}

	data := struct {
		IsHandFull bool
	}{
		IsHandFull: handCount >= handLimit,
	}

	if err := newCardModalTemplate.Execute(w, data); err != nil {
		log.Printf("render new card modal: %v", err)
	}
}

func AddCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	kind := normalizeKind(r.FormValue("kind"))
	iconInput := strings.TrimSpace(r.FormValue("icon"))
	icon := iconInput
	imageURL := ""
	targetZone := ZoneDeck
	targetZoneValue := strings.ToLower(strings.TrimSpace(r.FormValue("target_zone")))

	if title == "" {
		http.Error(w, "Title is required", http.StatusBadRequest)
		return
	}

	if kind == "" {
		http.Error(w, "Kind is required", http.StatusBadRequest)
		return
	}

	if targetZoneValue == string(ZoneHand) {
		targetZone = ZoneHand
	}

	if targetZone == ZoneHand {
		count, err := countCardsInZone(ZoneHand)
		if err != nil {
			http.Error(w, "Failed to evaluate hand size", http.StatusInternalServerError)
			return
		}
		if count >= handLimit {
			http.Error(w, "Hand is full", http.StatusBadRequest)
			return
		}
	}

	if looksLikeImageURL(iconInput) {
		imageURL = iconInput
		icon = ""
	}

	if icon == "" {
		icon = defaultIconForKind(kind)
	}

	err := insertCardToZone(title, kind, icon, imageURL, targetZone)
	if err != nil {
		http.Error(w, "Failed to add card", http.StatusInternalServerError)
		log.Printf("insert card: %v", err)
		return
	}

	renderBoard(w)
}

func DeckDraw(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	handCount, err := countCardsInZone(ZoneHand)
	if err != nil {
		http.Error(w, "Failed to evaluate hand size", http.StatusInternalServerError)
		return
	}
	if handCount >= handLimit {
		http.Error(w, "Hand is full", http.StatusBadRequest)
		return
	}

	var cardID int
	err = db.QueryRow(`
		SELECT id
		FROM cards
		WHERE zone = ?
		ORDER BY updated_at DESC, id DESC
		LIMIT 1
	`, ZoneDeck).Scan(&cardID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Deck is empty", http.StatusBadRequest)
			return
		}

		http.Error(w, "Failed to draw from deck", http.StatusInternalServerError)
		return
	}

	_, err = db.Exec(`
		UPDATE cards
		SET zone = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, ZoneHand, cardID)
	if err != nil {
		http.Error(w, "Failed to draw from deck", http.StatusInternalServerError)
		log.Printf("draw from deck: %v", err)
		return
	}

	renderBoard(w)
}

func DeckShuffle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	_, err := db.Exec(`
		UPDATE cards
		SET updated_at = strftime(
			'%Y-%m-%d %H:%M:%f',
			julianday('now') + ((abs(random()) % 86400000) / 86400000.0)
		)
		WHERE zone = ?
	`, ZoneDeck)
	if err != nil {
		http.Error(w, "Failed to shuffle deck", http.StatusInternalServerError)
		log.Printf("shuffle deck: %v", err)
		return
	}

	renderBoard(w)
}

func DiscardShuffle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	_, err := db.Exec(`
		UPDATE cards
		SET updated_at = strftime(
			'%Y-%m-%d %H:%M:%f',
			julianday('now') + ((abs(random()) % 86400000) / 86400000.0)
		)
		WHERE zone = ?
	`, ZoneDiscard)
	if err != nil {
		http.Error(w, "Failed to shuffle discard pile", http.StatusInternalServerError)
		log.Printf("shuffle discard pile: %v", err)
		return
	}

	renderBoard(w)
}

func FreezeShuffle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	_, err := db.Exec(`
		UPDATE cards
		SET updated_at = strftime(
			'%Y-%m-%d %H:%M:%f',
			julianday('now') + ((abs(random()) % 86400000) / 86400000.0)
		)
		WHERE zone = ?
	`, ZoneFrozen)
	if err != nil {
		http.Error(w, "Failed to shuffle ice pile", http.StatusInternalServerError)
		log.Printf("shuffle ice pile: %v", err)
		return
	}

	renderBoard(w)
}

func ViewDiscardPile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if r.URL.Query().Get("close") == "1" {
		return
	}

	rows, err := db.Query(`
		SELECT id, title, kind, icon, COALESCE(image_url, ''), zone
		FROM cards
		WHERE zone = ?
		ORDER BY updated_at DESC, id DESC
	`, ZoneDiscard)
	if err != nil {
		http.Error(w, "Failed to load discard pile", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	cards := []Card{}
	for rows.Next() {
		var card Card
		if err := rows.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Zone); err != nil {
			http.Error(w, "Failed to load discard pile", http.StatusInternalServerError)
			return
		}
		normalizeCardMedia(&card)
		cards = append(cards, card)
	}

	if err := rows.Err(); err != nil {
		http.Error(w, "Failed to load discard pile", http.StatusInternalServerError)
		return
	}

	handCount, err := countCardsInZone(ZoneHand)
	if err != nil {
		http.Error(w, "Failed to evaluate hand size", http.StatusInternalServerError)
		return
	}

	data := struct {
		Cards      []Card
		Count      int
		IsHandFull bool
	}{
		Cards:      cards,
		Count:      len(cards),
		IsHandFull: handCount >= handLimit,
	}

	if err := discardInspectorTemplate.Execute(w, data); err != nil {
		log.Printf("render discard inspector: %v", err)
	}
}

func ViewFreezePile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if r.URL.Query().Get("close") == "1" {
		return
	}

	rows, err := db.Query(`
		SELECT id, title, kind, icon, COALESCE(image_url, ''), zone
		FROM cards
		WHERE zone = ?
		ORDER BY updated_at DESC, id DESC
	`, ZoneFrozen)
	if err != nil {
		http.Error(w, "Failed to load ice pile", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	cards := []Card{}
	for rows.Next() {
		var card Card
		if err := rows.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Zone); err != nil {
			http.Error(w, "Failed to load ice pile", http.StatusInternalServerError)
			return
		}
		normalizeCardMedia(&card)
		cards = append(cards, card)
	}

	if err := rows.Err(); err != nil {
		http.Error(w, "Failed to load ice pile", http.StatusInternalServerError)
		return
	}

	handCount, err := countCardsInZone(ZoneHand)
	if err != nil {
		http.Error(w, "Failed to evaluate hand size", http.StatusInternalServerError)
		return
	}

	data := struct {
		Cards      []Card
		Count      int
		IsHandFull bool
	}{
		Cards:      cards,
		Count:      len(cards),
		IsHandFull: handCount >= handLimit,
	}

	if err := freezeInspectorTemplate.Execute(w, data); err != nil {
		log.Printf("render freeze inspector: %v", err)
	}
}

func ViewDeck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if r.URL.Query().Get("close") == "1" {
		return
	}

	rows, err := db.Query(`
		SELECT id, title, kind, icon, COALESCE(image_url, ''), zone
		FROM cards
		WHERE zone = ?
		ORDER BY updated_at DESC, id DESC
	`, ZoneDeck)
	if err != nil {
		http.Error(w, "Failed to load deck", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	cards := []Card{}
	for rows.Next() {
		var card Card
		if err := rows.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Zone); err != nil {
			http.Error(w, "Failed to load deck", http.StatusInternalServerError)
			return
		}
		normalizeCardMedia(&card)
		cards = append(cards, card)
	}

	if err := rows.Err(); err != nil {
		http.Error(w, "Failed to load deck", http.StatusInternalServerError)
		return
	}

	handCount, err := countCardsInZone(ZoneHand)
	if err != nil {
		http.Error(w, "Failed to evaluate hand size", http.StatusInternalServerError)
		return
	}

	data := struct {
		Cards       []Card
		IsDeckEmpty bool
		IsHandFull  bool
		Count       int
	}{
		Cards:       cards,
		IsDeckEmpty: len(cards) == 0,
		IsHandFull:  handCount >= handLimit,
		Count:       len(cards),
	}

	if err := deckInspectorTemplate.Execute(w, data); err != nil {
		log.Printf("render deck inspector: %v", err)
	}
}

func MoveCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	idValue := strings.TrimSpace(r.FormValue("id"))
	action := strings.TrimSpace(r.FormValue("action"))

	id, err := strconv.Atoi(idValue)
	if err != nil || id <= 0 {
		http.Error(w, "Invalid card id", http.StatusBadRequest)
		return
	}

	currentZone, err := cardZoneByID(id)
	if err != nil {
		http.Error(w, "Card not found", http.StatusNotFound)
		return
	}

	nextZone, ok := transitionZone(currentZone, action)
	if !ok {
		http.Error(w, "Invalid move", http.StatusBadRequest)
		return
	}

	switch nextZone {
	case ZoneHand:
		count, err := countCardsInZone(ZoneHand)
		if err != nil {
			http.Error(w, "Failed to evaluate hand size", http.StatusInternalServerError)
			return
		}
		if count >= handLimit {
			http.Error(w, "Hand is full", http.StatusBadRequest)
			return
		}
	case ZoneField:
		count, err := countCardsInZone(ZoneField)
		if err != nil {
			http.Error(w, "Failed to evaluate field size", http.StatusInternalServerError)
			return
		}
		if count >= fieldLimit {
			http.Error(w, "Field is full", http.StatusBadRequest)
			return
		}
	}

	_, err = db.Exec(`
		UPDATE cards
		SET zone = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, nextZone, id)
	if err != nil {
		http.Error(w, "Failed to move card", http.StatusInternalServerError)
		log.Printf("move card: %v", err)
		return
	}

	renderBoard(w)
}

func DeleteCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	idValue := strings.TrimSpace(r.FormValue("id"))
	id, err := strconv.Atoi(idValue)
	if err != nil || id <= 0 {
		http.Error(w, "Invalid card id", http.StatusBadRequest)
		return
	}

	_, err = db.Exec(`
		DELETE FROM cards
		WHERE id = ?
	`, id)
	if err != nil {
		http.Error(w, "Failed to delete card", http.StatusInternalServerError)
		log.Printf("delete card: %v", err)
		return
	}

	renderBoard(w)
}

func loadBoardData() (BoardData, error) {
	rows, err := db.Query(`
		SELECT id, title, kind, icon, COALESCE(image_url, ''), zone
		FROM cards
		ORDER BY updated_at DESC, id DESC
	`)
	if err != nil {
		return BoardData{}, err
	}
	defer rows.Close()

	data := BoardData{
		Deck:    ZoneData{Name: string(ZoneDeck), Label: "Deck"},
		Hand:    ZoneData{Name: string(ZoneHand), Label: "Hand Cards"},
		Field:   ZoneData{Name: string(ZoneField), Label: "Field"},
		Discard: ZoneData{Name: string(ZoneDiscard), Label: "Discard Pile"},
		Frozen:  ZoneData{Name: string(ZoneFrozen), Label: "Ice Pile"},
	}

	for rows.Next() {
		var card Card
		if err := rows.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Zone); err != nil {
			return BoardData{}, err
		}
		normalizeCardMedia(&card)

		switch card.Zone {
		case ZoneDeck:
			data.Deck.Cards = append(data.Deck.Cards, card)
		case ZoneHand:
			data.Hand.Cards = append(data.Hand.Cards, card)
		case ZoneField:
			data.Field.Cards = append(data.Field.Cards, card)
		case ZoneDiscard:
			data.Discard.Cards = append(data.Discard.Cards, card)
		case ZoneFrozen:
			data.Frozen.Cards = append(data.Frozen.Cards, card)
		}
	}

	if err := rows.Err(); err != nil {
		return BoardData{}, err
	}

	data.Deck.Preview = firstNCards(data.Deck.Cards, 5)
	data.Discard.Preview = firstNCards(data.Discard.Cards, 5)
	data.Frozen.Preview = firstNCards(data.Frozen.Cards, 5)
	data.HandPlaceholderPos = placeholderPositions(len(data.Hand.Cards), handLimit)
	data.FieldPlaceholderBadges = fieldPlaceholderBadges(len(data.Field.Cards), fieldLimit)
	data.IsDeckEmpty = len(data.Deck.Cards) == 0
	data.IsHandFull = len(data.Hand.Cards) >= handLimit
	data.IsFieldFull = len(data.Field.Cards) >= fieldLimit

	return data, nil
}

func firstNCards(cards []Card, n int) []Card {
	if n <= 0 || len(cards) == 0 {
		return []Card{}
	}

	if len(cards) < n {
		n = len(cards)
	}

	return cards[:n]
}

func placeholderPositions(usedSlots, limit int) []int {
	if limit <= 0 || usedSlots >= limit {
		return []int{}
	}

	if usedSlots < 0 {
		usedSlots = 0
	}

	positions := make([]int, 0, limit-usedSlots)
	for i := usedSlots + 1; i <= limit; i++ {
		positions = append(positions, i)
	}

	return positions
}

func fieldPlaceholderBadges(usedSlots, limit int) []string {
	if limit <= 0 || usedSlots >= limit {
		return []string{}
	}

	if usedSlots < 0 {
		usedSlots = 0
	}

	badges := make([]string, 0, limit-usedSlots)
	for i := usedSlots + 1; i <= limit; i++ {
		switch i {
		case 1:
			badges = append(badges, "🥇")
		case 2:
			badges = append(badges, "🥈")
		case 3:
			badges = append(badges, "🥉")
		default:
			badges = append(badges, strconv.Itoa(i))
		}
	}

	return badges
}

func insertCardToZone(title, kind, icon, imageURL string, zone Zone) error {
	if zone == "" {
		zone = ZoneDeck
	}

	_, err := db.Exec(`
		INSERT INTO cards(title, kind, icon, image_url, zone)
		VALUES (?, ?, ?, ?, ?)
	`, title, kind, icon, imageURL, zone)
	return err
}

func cardZoneByID(id int) (Zone, error) {
	var zone Zone
	err := db.QueryRow(`
		SELECT zone
		FROM cards
		WHERE id = ?
	`, id).Scan(&zone)
	return zone, err
}

func countCardsInZone(zone Zone) (int, error) {
	var count int
	err := db.QueryRow(`
		SELECT COUNT(*)
		FROM cards
		WHERE zone = ?
	`, zone).Scan(&count)
	return count, err
}

func transitionZone(current Zone, action string) (Zone, bool) {
	switch action {
	case "draw":
		return ZoneHand, current == ZoneDeck
	case "play":
		return ZoneField, current == ZoneHand
	case "return":
		return ZoneDeck, current == ZoneHand
	case "bench":
		return ZoneHand, current == ZoneField
	case "redeck":
		return ZoneDeck, current == ZoneField || current == ZoneDiscard || current == ZoneFrozen
	case "complete":
		return ZoneDiscard, current == ZoneField
	case "freeze":
		return ZoneFrozen, current == ZoneField
	case "recover":
		return ZoneHand, current == ZoneDiscard || current == ZoneFrozen
	default:
		return "", false
	}
}

func normalizeKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "movie":
		return "movie"
	case "game":
		return "game"
	case "book":
		return "book"
	case "series":
		return "series"
	default:
		return "other"
	}
}

func defaultIconForKind(kind string) string {
	switch kind {
	case "movie":
		return "🎬"
	case "game":
		return "🎮"
	case "book":
		return "📚"
	case "series":
		return "📺"
	default:
		return "🎴"
	}
}

func looksLikeImageURL(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}

	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "data:image/") {
		return true
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}

	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}

	return parsed.Host != ""
}

func normalizeCardMedia(card *Card) {
	if card == nil {
		return
	}

	if card.ImageURL == "" && looksLikeImageURL(card.Icon) {
		card.ImageURL = card.Icon
		card.Icon = defaultIconForKind(card.Kind)
	}
}
