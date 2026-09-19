package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	indexTemplate            = template.Must(template.ParseFiles("templates/index.html"))
	boardTemplate            = template.Must(template.ParseFiles("templates/board.html"))
	newCardModalTemplate     = template.Must(template.ParseFiles("templates/new_card_modal.html"))
	mediaSearchTemplate      = template.Must(template.ParseFiles("templates/media_search_results.html"))
	deckInspectorTemplate    = template.Must(template.ParseFiles("templates/deck_inspector.html"))
	discardInspectorTemplate = template.Must(template.ParseFiles("templates/discard_inspector.html"))
)

const (
	handLimit  = 7
	fieldLimit = 4
)

type MediaSearchResult struct {
	Title      string
	Kind       string
	Icon       string
	ImageURL   string
	Source     string
	ExternalID string
	Subtitle   string
}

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

	if err := newCardModalTemplate.Execute(w, nil); err != nil {
		log.Printf("render new card modal: %v", err)
	}
}

func SearchCardMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("query"))
	kind := normalizeKind(r.URL.Query().Get("kind"))

	if query == "" {
		if err := mediaSearchTemplate.Execute(w, struct {
			Results []MediaSearchResult
			Error   string
		}{Error: "Enter a title to search."}); err != nil {
			log.Printf("render empty search: %v", err)
		}
		return
	}

	results, err := fetchMediaResults(kind, query)
	if err != nil {
		if renderErr := mediaSearchTemplate.Execute(w, struct {
			Results []MediaSearchResult
			Error   string
		}{
			Error: err.Error(),
		}); renderErr != nil {
			log.Printf("render media search error: %v", renderErr)
		}
		return
	}

	if err := mediaSearchTemplate.Execute(w, struct {
		Results []MediaSearchResult
		Error   string
	}{
		Results: results,
	}); err != nil {
		log.Printf("render media search: %v", err)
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

	err := insertCardToZone(title, kind, icon, imageURL, "manual", "", targetZone)
	if err != nil {
		http.Error(w, "Failed to add card", http.StatusInternalServerError)
		log.Printf("insert card: %v", err)
		return
	}

	renderBoard(w)
}

func AddCardFromSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	kind := normalizeKind(r.FormValue("kind"))
	icon := strings.TrimSpace(r.FormValue("icon"))
	imageURL := strings.TrimSpace(r.FormValue("image_url"))
	source := strings.TrimSpace(r.FormValue("source"))
	externalID := strings.TrimSpace(r.FormValue("external_id"))

	if title == "" || kind == "" {
		http.Error(w, "Invalid media selection", http.StatusBadRequest)
		return
	}

	if icon == "" {
		icon = defaultIconForKind(kind)
	}

	if err := insertCard(title, kind, icon, imageURL, source, externalID); err != nil {
		http.Error(w, "Failed to add selected card", http.StatusInternalServerError)
		log.Printf("insert selected card: %v", err)
		return
	}

	renderBoard(w)
}

func GenerateMockCards(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Failed to start mock generation", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
		DELETE FROM cards
		WHERE title LIKE '[MOCK] %'
	`)
	if err != nil {
		http.Error(w, "Failed to reset mock cards", http.StatusInternalServerError)
		return
	}

	type mockCard struct {
		title string
		kind  string
		icon  string
		zone  Zone
	}

	mockCards := []mockCard{
		{title: "[MOCK] Baldur's Gate 3", kind: "game", icon: "🎮", zone: ZoneDeck},
		{title: "[MOCK] The Name of the Wind", kind: "book", icon: "📘", zone: ZoneDeck},
		{title: "[MOCK] The Wire", kind: "series", icon: "🎬", zone: ZoneDeck},

		{title: "[MOCK] Hades II", kind: "game", icon: "🕹️", zone: ZoneHand},
		{title: "[MOCK] Project Hail Mary", kind: "book", icon: "📚", zone: ZoneHand},
		{title: "[MOCK] Severance S2", kind: "series", icon: "🎞️", zone: ZoneHand},

		{title: "[MOCK] Elden Ring DLC", kind: "game", icon: "⚔️", zone: ZoneField},
		{title: "[MOCK] Dune", kind: "book", icon: "🏜️", zone: ZoneField},
		{title: "[MOCK] Andor", kind: "series", icon: "🚀", zone: ZoneField},

		{title: "[MOCK] Disco Elysium", kind: "game", icon: "🃏", zone: ZoneDiscard},
		{title: "[MOCK] Silo", kind: "series", icon: "🛢️", zone: ZoneDiscard},
		{title: "[MOCK] The Hobbit", kind: "book", icon: "🧭", zone: ZoneDiscard},
	}

	stmt, err := tx.Prepare(`
		INSERT INTO cards(title, kind, icon, zone)
		VALUES (?, ?, ?, ?)
	`)
	if err != nil {
		http.Error(w, "Failed to prepare mock generation", http.StatusInternalServerError)
		return
	}
	defer stmt.Close()

	for _, card := range mockCards {
		_, err = stmt.Exec(card.title, card.kind, card.icon, card.zone)
		if err != nil {
			http.Error(w, "Failed to create mock cards", http.StatusInternalServerError)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, "Failed to save mock cards", http.StatusInternalServerError)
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
		SELECT id, title, kind, icon, COALESCE(image_url, ''), COALESCE(source, ''), COALESCE(external_id, ''), zone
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
		if err := rows.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Source, &card.ExternalID, &card.Zone); err != nil {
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

	data := struct {
		Cards []Card
	}{
		Cards: cards,
	}

	if err := discardInspectorTemplate.Execute(w, data); err != nil {
		log.Printf("render discard inspector: %v", err)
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
		SELECT id, title, kind, icon, COALESCE(image_url, ''), COALESCE(source, ''), COALESCE(external_id, ''), zone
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
		if err := rows.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Source, &card.ExternalID, &card.Zone); err != nil {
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

	data := struct {
		Cards []Card
	}{
		Cards: cards,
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
		SELECT id, title, kind, icon, COALESCE(image_url, ''), COALESCE(source, ''), COALESCE(external_id, ''), zone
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
	}

	for rows.Next() {
		var card Card
		if err := rows.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Source, &card.ExternalID, &card.Zone); err != nil {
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
		}
	}

	if err := rows.Err(); err != nil {
		return BoardData{}, err
	}

	data.Deck.Preview = firstNCards(data.Deck.Cards, 5)
	data.Discard.Preview = firstNCards(data.Discard.Cards, 5)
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

func insertCard(title, kind, icon, imageURL, source, externalID string) error {
	return insertCardToZone(title, kind, icon, imageURL, source, externalID, ZoneDeck)
}

func insertCardToZone(title, kind, icon, imageURL, source, externalID string, zone Zone) error {
	if zone == "" {
		zone = ZoneDeck
	}

	_, err := db.Exec(`
		INSERT INTO cards(title, kind, icon, image_url, source, external_id, zone)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, title, kind, icon, imageURL, source, externalID, zone)
	return err
}

func fetchMediaResults(kind, query string) ([]MediaSearchResult, error) {
	switch kind {
	case "movie":
		return searchMovies(query)
	case "series":
		return searchSeries(query)
	case "book":
		return searchBooks(query)
	case "game":
		return searchGames(query)
	default:
		return []MediaSearchResult{}, nil
	}
}

func searchMovies(query string) ([]MediaSearchResult, error) {
	type imdbSuggestionResponse struct {
		Items []struct {
			ID    string `json:"id"`
			Title string `json:"l"`
			Type  string `json:"qid"`
			Year  int    `json:"y"`
			Image struct {
				URL string `json:"imageUrl"`
			} `json:"i"`
		} `json:"d"`
	}

	var payload imdbSuggestionResponse
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return []MediaSearchResult{}, nil
	}

	firstChar := "x"
	for _, r := range strings.ToLower(trimmed) {
		if r >= 'a' && r <= 'z' {
			firstChar = string(r)
			break
		}
	}

	endpoint := "https://v3.sg.media-imdb.com/suggestion/" + firstChar + "/" + url.QueryEscape(trimmed) + ".json"
	if err := fetchJSON(endpoint, &payload); err != nil {
		return nil, err
	}

	results := make([]MediaSearchResult, 0, len(payload.Items))
	for _, item := range payload.Items {
		if len(results) >= 8 {
			break
		}

		// Keep movie-like entries only.
		if item.Type != "movie" {
			continue
		}

		title := strings.TrimSpace(item.Title)
		if title == "" {
			continue
		}

		year := ""
		if item.Year > 0 {
			year = fmt.Sprintf("%d", item.Year)
		}

		results = append(results, MediaSearchResult{
			Title:      title,
			Kind:       "movie",
			Icon:       defaultIconForKind("movie"),
			ImageURL:   strings.TrimSpace(item.Image.URL),
			Source:     "imdb-suggest",
			ExternalID: strings.TrimSpace(item.ID),
			Subtitle:   year,
		})
	}

	return results, nil
}

func searchSeries(query string) ([]MediaSearchResult, error) {
	type tvMazeItem struct {
		Show struct {
			ID        int    `json:"id"`
			Name      string `json:"name"`
			Premiered string `json:"premiered"`
			Image     struct {
				Medium string `json:"medium"`
			} `json:"image"`
		} `json:"show"`
	}

	var payload []tvMazeItem
	url := "https://api.tvmaze.com/search/shows?q=" + url.QueryEscape(query)
	if err := fetchJSON(url, &payload); err != nil {
		return nil, err
	}

	results := make([]MediaSearchResult, 0, len(payload))
	for i, item := range payload {
		if i >= 8 {
			break
		}

		year := ""
		if len(item.Show.Premiered) >= 4 {
			year = item.Show.Premiered[:4]
		}

		results = append(results, MediaSearchResult{
			Title:      item.Show.Name,
			Kind:       "series",
			Icon:       defaultIconForKind("series"),
			ImageURL:   item.Show.Image.Medium,
			Source:     "tvmaze",
			ExternalID: fmt.Sprintf("%d", item.Show.ID),
			Subtitle:   year,
		})
	}

	return results, nil
}

func searchBooks(query string) ([]MediaSearchResult, error) {
	type openLibraryResponse struct {
		Docs []struct {
			Key              string   `json:"key"`
			Title            string   `json:"title"`
			CoverID          int      `json:"cover_i"`
			FirstPublishYear int      `json:"first_publish_year"`
			AuthorName       []string `json:"author_name"`
		} `json:"docs"`
	}

	var payload openLibraryResponse
	url := "https://openlibrary.org/search.json?q=" + url.QueryEscape(query) + "&limit=8"
	if err := fetchJSON(url, &payload); err != nil {
		return nil, err
	}

	results := make([]MediaSearchResult, 0, len(payload.Docs))
	for _, item := range payload.Docs {
		if strings.TrimSpace(item.Title) == "" {
			continue
		}

		imageURL := ""
		if item.CoverID > 0 {
			imageURL = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-M.jpg", item.CoverID)
		}

		author := ""
		if len(item.AuthorName) > 0 {
			author = item.AuthorName[0]
		}

		subtitle := strings.TrimSpace(author)
		if item.FirstPublishYear > 0 {
			if subtitle == "" {
				subtitle = fmt.Sprintf("%d", item.FirstPublishYear)
			} else {
				subtitle = fmt.Sprintf("%s • %d", subtitle, item.FirstPublishYear)
			}
		}

		results = append(results, MediaSearchResult{
			Title:      item.Title,
			Kind:       "book",
			Icon:       defaultIconForKind("book"),
			ImageURL:   imageURL,
			Source:     "openlibrary",
			ExternalID: item.Key,
			Subtitle:   subtitle,
		})
	}

	if len(results) > 8 {
		results = results[:8]
	}
	return results, nil
}

func searchGames(query string) ([]MediaSearchResult, error) {
	type cheapSharkItem struct {
		GameID string `json:"gameID"`
		Name   string `json:"external"`
		Thumb  string `json:"thumb"`
	}

	var payload []cheapSharkItem
	url := "https://www.cheapshark.com/api/1.0/games?title=" + url.QueryEscape(query) + "&limit=8"
	if err := fetchJSON(url, &payload); err != nil {
		return nil, err
	}

	results := make([]MediaSearchResult, 0, len(payload))
	for _, item := range payload {
		if strings.TrimSpace(item.Name) == "" {
			continue
		}

		results = append(results, MediaSearchResult{
			Title:      item.Name,
			Kind:       "game",
			Icon:       defaultIconForKind("game"),
			ImageURL:   item.Thumb,
			Source:     "cheapshark",
			ExternalID: item.GameID,
		})
	}

	if len(results) > 8 {
		results = results[:8]
	}
	return results, nil
}

func fetchJSON(endpoint string, out any) error {
	client := http.Client{Timeout: 8 * time.Second}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}

	req.Header.Set("User-Agent", "cardlog/1.0")

	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("remote status %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
	}

	return json.NewDecoder(res.Body).Decode(out)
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
	case "complete":
		return ZoneDiscard, current == ZoneField
	case "recover":
		return ZoneHand, current == ZoneDiscard
	case "requeue":
		return ZoneHand, current == ZoneDiscard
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
