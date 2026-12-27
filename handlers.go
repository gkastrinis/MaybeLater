package main

import (
	"database/sql"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"sort"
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
	statsInspectorTemplate   = template.Must(template.ParseFiles("templates/stats_inspector.html"))
)

const (
	handLimit  = 5
	fieldLimit = 3
)

const (
	boardActionDraw    = "draw"
	boardActionShuffle = "shuffle"
)

type ActionSettings struct {
	DrawEnabled    bool
	ShuffleEnabled bool
	HideBlastCards bool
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

type cardForm struct {
	Card
	IsHandFull bool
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

	data := cardForm{Card: Card{Kind: "game"}, IsHandFull: handCount >= handLimit}

	if err := newCardModalTemplate.Execute(w, data); err != nil {
		log.Printf("render new card modal: %v", err)
	}
}

func EditCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil || id <= 0 {
		http.Error(w, "Invalid card ID", http.StatusBadRequest)
		return
	}
	var c Card
	err = db.QueryRow(`
 SELECT id, title, kind, icon, COALESCE(image_url, ''), COALESCE(link_url, ''), is_foil
 FROM cards WHERE id = ? AND zone <> ?
 `, id, ZoneBlast).Scan(&c.ID, &c.Title, &c.Kind, &c.Icon, &c.ImageURL, &c.Link, &c.IsFoil)
	if err == sql.ErrNoRows {
		http.Error(w, "Card not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "Failed to load card", http.StatusInternalServerError)
		return
	}
	normalizeCardMedia(&c)
	if r.Method == http.MethodGet {
		if c.ImageURL == "" && c.Icon != defaultIconForKind(c.Kind) {
			c.ImageURL = c.Icon
		}
		if err := newCardModalTemplate.Execute(w, cardForm{Card: c}); err != nil {
			log.Printf("render edit card: %v", err)
		}
		return
	}
	updated, ok := readCardForm(w, r)
	if !ok {
		return
	}
	result, err := db.Exec(`
 UPDATE cards SET title = ?, kind = ?, icon = ?, image_url = ?, link_url = ?, is_foil = ?
 WHERE id = ? AND zone <> ?
 `, updated.Title, updated.Kind, updated.Icon, updated.ImageURL, updated.Link, updated.IsFoil, id, ZoneBlast)
	if err != nil {
		http.Error(w, "Failed to save card", http.StatusInternalServerError)
		return
	}
	if n, err := result.RowsAffected(); err == nil && n == 0 {
		http.Error(w, "Card not found", http.StatusNotFound)
		return
	}
	renderBoard(w)
}

func readCardForm(w http.ResponseWriter, r *http.Request) (Card, bool) {
	c := Card{
		Title:  strings.TrimSpace(r.PostFormValue("title")),
		Kind:   normalizeKind(r.PostFormValue("kind")),
		Icon:   strings.TrimSpace(r.PostFormValue("icon")),
		Link:   strings.TrimSpace(r.PostFormValue("link")),
		IsFoil: r.PostFormValue("is_foil") == "1",
	}
	if c.Title == "" || c.Kind == "" {
		http.Error(w, "Title and kind are required", http.StatusBadRequest)
		return c, false
	}
	if c.Link != "" && !looksLikeExternalURL(c.Link) {
		http.Error(w, "Link must be a valid HTTP/HTTPS URL", http.StatusBadRequest)
		return c, false
	}
	if looksLikeImageURL(c.Icon) {
		c.ImageURL = c.Icon
		c.Icon = ""
	}
	if c.Icon == "" {
		c.Icon = defaultIconForKind(c.Kind)
	}
	return c, true
}

func AddCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	c, ok := readCardForm(w, r)
	if !ok {
		return
	}
	targetZone := ZoneDeck
	targetZoneValue := strings.ToLower(strings.TrimSpace(r.FormValue("target_zone")))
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

	err := insertCardToZone(c.Title, c.Kind, c.Icon, c.ImageURL, c.Link, targetZone, c.IsFoil)
	if err != nil {
		http.Error(w, "Failed to add card", http.StatusInternalServerError)
		log.Printf("insert card: %v", err)
		return
	}

	renderBoard(w)
}

func AddBlastCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		promptTitle := strings.TrimSpace(r.Header.Get("HX-Prompt"))
		if decoded, err := url.PathUnescape(promptTitle); err == nil {
			promptTitle = decoded
		}
		title = strings.TrimSpace(promptTitle)
	}
	if title == "" {
		http.Error(w, "Title is required", http.StatusBadRequest)
		return
	}

	err := insertCardToZone(title, "misc", "💥", "", "", ZoneBlast, false)
	if err != nil {
		http.Error(w, "Failed to add blast card", http.StatusInternalServerError)
		log.Printf("insert blast card: %v", err)
		return
	}

	renderBoard(w)
}

func DeckDraw(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	settings, err := loadActionSettings()
	if err != nil {
		http.Error(w, "Failed to load action settings", http.StatusInternalServerError)
		return
	}
	if !settings.DrawEnabled {
		http.Error(w, "Draw action is disabled", http.StatusBadRequest)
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
		ORDER BY pile_index DESC, id DESC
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

	if err := moveCardToZone(cardID, ZoneHand); err != nil {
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

	settings, err := loadActionSettings()
	if err != nil {
		http.Error(w, "Failed to load action settings", http.StatusInternalServerError)
		return
	}
	if !settings.ShuffleEnabled {
		http.Error(w, "Shuffle action is disabled", http.StatusBadRequest)
		return
	}

	if err := shuffleZone(ZoneDeck); err != nil {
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

	if err := shuffleZone(ZoneDiscard); err != nil {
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

	if err := shuffleZone(ZoneFrozen); err != nil {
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
		SELECT id, title, kind, icon, COALESCE(image_url, ''), COALESCE(link_url, ''), zone, COALESCE(is_thawed, 0), COALESCE(is_dropped, 0), COALESCE(is_foil, 0)
		FROM cards
		WHERE zone = ?
		ORDER BY pile_index DESC, id DESC
	`, ZoneDiscard)
	if err != nil {
		http.Error(w, "Failed to load discard pile", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	cards := []Card{}
	for rows.Next() {
		var card Card
		if err := scanCard(rows, &card); err != nil {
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
		SELECT id, title, kind, icon, COALESCE(image_url, ''), COALESCE(link_url, ''), zone, COALESCE(is_thawed, 0), COALESCE(is_dropped, 0), COALESCE(is_foil, 0)
		FROM cards
		WHERE zone = ?
		ORDER BY is_thawed DESC, pile_index DESC, id DESC
	`, ZoneFrozen)
	if err != nil {
		http.Error(w, "Failed to load ice pile", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	cards := []Card{}
	for rows.Next() {
		var card Card
		if err := scanCard(rows, &card); err != nil {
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
		SELECT id, title, kind, icon, COALESCE(image_url, ''), COALESCE(link_url, ''), zone, COALESCE(is_thawed, 0), COALESCE(is_dropped, 0), COALESCE(is_missing, 0), COALESCE(is_foil, 0)
		FROM cards
		WHERE zone = ?
		ORDER BY pile_index DESC, id DESC
	`, ZoneDeck)
	if err != nil {
		http.Error(w, "Failed to load deck", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	cards := []Card{}
	for rows.Next() {
		var card Card
		if err := rows.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Link, &card.Zone, &card.IsThawed, &card.IsDropped, &card.IsMissing, &card.IsFoil); err != nil {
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

type KindStats struct {
	Kind         string
	Label        string
	Icon         string
	Total        int
	BarPercent   float64
	FieldCount   int
	HandCount    int
	DeckCount    int
	DiscardCount int
	IceCount     int
	FieldPercent float64
	HandPercent  float64
	DeckPercent  float64
	DiscardPct   float64
	IcePercent   float64
}

type InspectorZoneCards struct {
	Key   string
	Label string
	Cards []Card
}

type StatsInspectorData struct {
	Rows           []KindStats
	Zones          []InspectorZoneCards
	HasAnyCards    bool
	DrawEnabled    bool
	ShuffleEnabled bool
	HideBlastCards bool
}

func ViewStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if r.URL.Query().Get("close") == "1" {
		return
	}

	boardData, err := loadBoardData()
	if err != nil {
		http.Error(w, "Failed to load stats", http.StatusInternalServerError)
		log.Printf("load stats: %v", err)
		return
	}

	rows := buildKindStatsRows(boardData)
	zoneCards := buildInspectorZoneCards(boardData)
	data := StatsInspectorData{
		Rows:           rows,
		Zones:          zoneCards,
		HasAnyCards:    totalCardCount(zoneCards) > 0,
		DrawEnabled:    boardData.DrawEnabled,
		ShuffleEnabled: boardData.ShuffleEnabled,
		HideBlastCards: boardData.HideBlastCards,
	}

	if err := statsInspectorTemplate.Execute(w, data); err != nil {
		log.Printf("render stats inspector: %v", err)
	}
}

func ToggleBoardAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	action := strings.ToLower(strings.TrimSpace(r.FormValue("action")))
	switch action {
	case boardActionDraw, boardActionShuffle, "hide-blast-cards":
	default:
		http.Error(w, "Invalid action", http.StatusBadRequest)
		return
	}

	enabledValue := strings.ToLower(strings.TrimSpace(r.FormValue("enabled")))
	var enabled bool
	switch enabledValue {
	case "1", "true", "yes", "on":
		enabled = true
	case "0", "false", "no", "off":
		enabled = false
	default:
		http.Error(w, "Invalid enabled value", http.StatusBadRequest)
		return
	}

	if err := updateActionSetting(action, enabled); err != nil {
		http.Error(w, "Failed to update action setting", http.StatusInternalServerError)
		log.Printf("update action setting: %v", err)
		return
	}

	renderBoard(w)
}

func buildInspectorZoneCards(boardData BoardData) []InspectorZoneCards {
	return []InspectorZoneCards{
		{Key: "field", Label: "Field", Cards: boardData.Field.Cards},
		{Key: "hand", Label: "Hand", Cards: boardData.Hand.Cards},
		{Key: "blast", Label: "Blast", Cards: boardData.Blast.Cards},
		{Key: "deck", Label: "Deck", Cards: boardData.Deck.Cards},
		{Key: "frozen", Label: "Ice", Cards: boardData.Frozen.Cards},
		{Key: "discard", Label: "Done", Cards: boardData.Discard.Cards},
	}
}

func totalCardCount(zones []InspectorZoneCards) int {
	total := 0
	for _, zone := range zones {
		total += len(zone.Cards)
	}
	return total
}

func buildKindStatsRows(boardData BoardData) []KindStats {
	statsByKind := map[string]*KindStats{}
	accumulateZoneKindStats(statsByKind, boardData.Field.Cards, ZoneField)
	accumulateZoneKindStats(statsByKind, boardData.Hand.Cards, ZoneHand)
	accumulateZoneKindStats(statsByKind, boardData.Deck.Cards, ZoneDeck)
	accumulateZoneKindStats(statsByKind, boardData.Discard.Cards, ZoneDiscard)
	accumulateZoneKindStats(statsByKind, boardData.Frozen.Cards, ZoneFrozen)
	finalizeKindStats(statsByKind)

	knownOrder := []string{"game", "book", "series", "movie", "misc"}
	rows := make([]KindStats, 0, len(statsByKind))
	usedKinds := map[string]bool{}

	for _, kind := range knownOrder {
		row, ok := statsByKind[kind]
		if !ok || row.Total == 0 {
			continue
		}
		rows = append(rows, *row)
		usedKinds[kind] = true
	}

	remaining := make([]string, 0, len(statsByKind))
	for kind, row := range statsByKind {
		if row.Total == 0 || usedKinds[kind] {
			continue
		}
		remaining = append(remaining, kind)
	}
	sort.Strings(remaining)

	for _, kind := range remaining {
		rows = append(rows, *statsByKind[kind])
	}

	return rows
}

func accumulateZoneKindStats(statsByKind map[string]*KindStats, cards []Card, zone Zone) {
	for _, card := range cards {
		kind := normalizeKind(card.Kind)
		if kind == "" {
			continue
		}
		row, exists := statsByKind[kind]
		if !exists {
			row = &KindStats{
				Kind:  kind,
				Label: displayLabelForKind(kind),
				Icon:  defaultIconForKind(kind),
			}
			statsByKind[kind] = row
		}

		row.Total++
		switch zone {
		case ZoneField:
			row.FieldCount++
		case ZoneHand:
			row.HandCount++
		case ZoneDeck:
			row.DeckCount++
		case ZoneDiscard:
			row.DiscardCount++
		case ZoneFrozen:
			row.IceCount++
		}
	}
}

func finalizeKindStats(statsByKind map[string]*KindStats) {
	maxKindTotal := 0
	for _, row := range statsByKind {
		if row.Total > maxKindTotal {
			maxKindTotal = row.Total
		}
	}
	if maxKindTotal <= 0 {
		return
	}

	maxScale := 100.0 / float64(maxKindTotal)
	for _, row := range statsByKind {
		if row.Total == 0 {
			continue
		}

		row.BarPercent = float64(row.Total) * maxScale
		totalScale := 100.0 / float64(row.Total)
		row.FieldPercent = float64(row.FieldCount) * totalScale
		row.HandPercent = float64(row.HandCount) * totalScale
		row.DeckPercent = float64(row.DeckCount) * totalScale
		row.DiscardPct = float64(row.DiscardCount) * totalScale
		row.IcePercent = float64(row.IceCount) * totalScale
	}
}

func displayLabelForKind(kind string) string {
	switch kind {
	case "movie":
		return "Movie"
	case "game":
		return "Game"
	case "book":
		return "Book"
	case "series":
		return "Series"
	case "misc":
		return "Misc"
	default:
		return kind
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
	if action == "toggle-missing" {
		if currentZone != ZoneDeck {
			http.Error(w, "Invalid move", http.StatusBadRequest)
			return
		}
		if _, err := db.Exec(`UPDATE cards SET is_missing = CASE is_missing WHEN 1 THEN 0 ELSE 1 END WHERE id = ?`, id); err != nil {
			http.Error(w, "Failed to update card", http.StatusInternalServerError)
			return
		}
		renderBoard(w)
		return
	}

	if action == "thaw" || action == "refreeze" {
		if currentZone != ZoneFrozen {
			http.Error(w, "Invalid move", http.StatusBadRequest)
			return
		}

		setThawed := action == "thaw"
		if err := setFrozenCardThawed(id, setThawed); err != nil {
			http.Error(w, "Failed to move card", http.StatusInternalServerError)
			log.Printf("set frozen thawed state: %v", err)
			return
		}

		renderBoard(w)
		return
	}
	if action == "drop" || action == "gold" {
		if currentZone != ZoneDiscard {
			http.Error(w, "Invalid move", http.StatusBadRequest)
			return
		}
		_, err := db.Exec(`UPDATE cards SET is_dropped = ? WHERE id = ?`, boolToSQLiteInt(action == "drop"), id)
		if err != nil {
			http.Error(w, "Failed to update card", http.StatusInternalServerError)
			return
		}
		renderBoard(w)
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

	if err := moveCardToZone(id, nextZone); err != nil {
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

func UpdateCardLink(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id := parsePositiveInt(r.FormValue("id"))
	if id <= 0 {
		http.Error(w, "Invalid card id", http.StatusBadRequest)
		return
	}

	linkURL := strings.TrimSpace(r.FormValue("link"))
	if linkURL == "" {
		linkURL = strings.TrimSpace(r.Header.Get("HX-Prompt"))
	}
	if linkURL != "" && !looksLikeExternalURL(linkURL) {
		http.Error(w, "Link must be a valid HTTP/HTTPS URL", http.StatusBadRequest)
		return
	}

	_, err := db.Exec(`
		UPDATE cards
		SET link_url = ?
		WHERE id = ?
	`, linkURL, id)
	if err != nil {
		http.Error(w, "Failed to update card link", http.StatusInternalServerError)
		log.Printf("update card link: %v", err)
		return
	}

	renderBoard(w)
}

func UpdateCardArt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id := parsePositiveInt(r.FormValue("id"))
	if id <= 0 {
		http.Error(w, "Invalid card id", http.StatusBadRequest)
		return
	}

	artURL := strings.TrimSpace(r.FormValue("art_url"))
	if artURL == "" {
		artURL = strings.TrimSpace(r.Header.Get("HX-Prompt"))
	}
	if artURL != "" && !looksLikeImageURL(artURL) {
		http.Error(w, "Art URL must be a valid HTTP/HTTPS image URL", http.StatusBadRequest)
		return
	}

	_, err := db.Exec(`
		UPDATE cards
		SET image_url = ?
		WHERE id = ?
	`, artURL, id)
	if err != nil {
		http.Error(w, "Failed to update art URL", http.StatusInternalServerError)
		log.Printf("update card art url: %v", err)
		return
	}

	renderBoard(w)
}

func ToggleCardFoil(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := parsePositiveInt(r.FormValue("id"))
	if id <= 0 {
		http.Error(w, "Invalid card id", http.StatusBadRequest)
		return
	}
	if _, err := db.Exec(`UPDATE cards SET is_foil = CASE is_foil WHEN 1 THEN 0 ELSE 1 END WHERE id = ?`, id); err != nil {
		http.Error(w, "Failed to update foil", http.StatusInternalServerError)
		log.Printf("toggle card foil: %v", err)
		return
	}
	renderBoard(w)
}

func loadBoardData() (BoardData, error) {
	rows, err := db.Query(`
		SELECT id, title, kind, icon, COALESCE(image_url, ''), COALESCE(link_url, ''), zone, COALESCE(is_thawed, 0), COALESCE(is_dropped, 0), COALESCE(is_missing, 0), pile_index, COALESCE(is_foil, 0)
		FROM cards
		ORDER BY pile_index DESC, id DESC
	`)
	if err != nil {
		return BoardData{}, err
	}
	defer rows.Close()

	data := BoardData{
		Deck:    ZoneData{},
		Hand:    ZoneData{},
		Field:   ZoneData{},
		Blast:   ZoneData{},
		Discard: ZoneData{},
		Frozen:  ZoneData{},
	}

	for rows.Next() {
		var card Card
		if err := scanCardWithPileIndex(rows, &card); err != nil {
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
		case ZoneBlast:
			data.Blast.Cards = append(data.Blast.Cards, card)
		case ZoneDiscard:
			data.Discard.Cards = append(data.Discard.Cards, card)
		case ZoneFrozen:
			data.Frozen.Cards = append(data.Frozen.Cards, card)
		}
	}
	sort.SliceStable(data.Field.Cards, func(i, j int) bool {
		return data.Field.Cards[i].PileIndex < data.Field.Cards[j].PileIndex
	})

	if err := rows.Err(); err != nil {
		return BoardData{}, err
	}

	settings, err := loadActionSettings()
	if err != nil {
		return BoardData{}, err
	}

	data.Frozen.Cards = orderFrozenCards(data.Frozen.Cards)

	data.Deck.Preview = firstNCards(data.Deck.Cards, 5)
	data.Discard.Preview = firstNCards(data.Discard.Cards, 8)
	for _, card := range data.Frozen.Cards {
		if card.IsThawed {
			data.ThawedPreview = append(data.ThawedPreview, card)
		} else {
			data.FrozenPreview = append(data.FrozenPreview, card)
			data.FrozenCardCount++
		}
	}
	data.ThawedPreview = firstNCards(data.ThawedPreview, 5)
	data.FrozenPreview = firstNCards(data.FrozenPreview, 1)
	frozenStackSize := data.FrozenCardCount
	if frozenStackSize > 5 {
		frozenStackSize = 5
	}
	if frozenStackSize > 1 {
		data.FrozenBackSlots = make([]int, frozenStackSize-1)
		for i := range data.FrozenBackSlots {
			data.FrozenBackSlots[i] = i
		}
	}
	thawedStackIndex := 0
	for i := range data.ThawedPreview {
		if data.ThawedPreview[i].IsThawed {
			data.ThawedPreview[i].ThawedStackIndex = thawedStackIndex
			thawedStackIndex++
		}
	}
	for i := range data.ThawedPreview {
		if data.ThawedPreview[i].IsThawed {
			data.ThawedPreview[i].ThawedStackCount = thawedStackIndex
		}
	}
	data.HandPlaceholderPos = placeholderPositions(len(data.Hand.Cards), handLimit)
	data.FieldPlaceholderPos = placeholderPositions(len(data.Field.Cards), fieldLimit)
	data.IsDeckEmpty = len(data.Deck.Cards) == 0
	data.IsHandFull = len(data.Hand.Cards) >= handLimit
	data.IsFieldFull = len(data.Field.Cards) >= fieldLimit
	data.DrawEnabled = settings.DrawEnabled
	data.ShuffleEnabled = settings.ShuffleEnabled
	data.HideBlastCards = settings.HideBlastCards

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

func insertCardToZone(title, kind, icon, imageURL, linkURL string, zone Zone, isFoil bool) error {
	if zone == "" {
		zone = ZoneDeck
	}

	_, err := db.Exec(`
		INSERT INTO cards(title, kind, icon, image_url, link_url, zone, is_foil, pile_index)
		SELECT ?, ?, ?, ?, ?, ?, ?, COALESCE(MAX(pile_index), 0) + 1
		FROM cards
		WHERE zone = ?
	`, title, kind, icon, imageURL, linkURL, zone, isFoil, zone)
	return err
}

func moveCardToZone(id int, zone Zone) error {
	_, err := db.Exec(`
		UPDATE cards
		SET
			zone = ?,
			is_thawed = 0,
			is_dropped = 0,
			pile_index = (
				SELECT COALESCE(MAX(pile_index), 0) + 1
				FROM cards
				WHERE zone = ?
			)
		WHERE id = ?
	`, zone, zone, id)
	return err
}

func shuffleZone(zone Zone) error {
	if zone == ZoneFrozen {
		return shuffleFrozenZone()
	}

	_, err := db.Exec(`
		WITH shuffled AS (
			SELECT id, ROW_NUMBER() OVER (ORDER BY random()) AS new_index
			FROM cards
			WHERE zone = ?
		)
		UPDATE cards
		SET pile_index = (
			SELECT new_index
			FROM shuffled
			WHERE shuffled.id = cards.id
		)
		WHERE zone = ?
	`, zone, zone)
	return err
}

func shuffleFrozenZone() error {
	_, err := db.Exec(`
		WITH shuffled AS (
			SELECT
				id,
				is_thawed,
				ROW_NUMBER() OVER (PARTITION BY is_thawed ORDER BY random()) AS group_index
			FROM cards
			WHERE zone = ?
		),
		blue_count AS (
			SELECT COUNT(*) AS total
			FROM cards
			WHERE zone = ? AND is_thawed = 0
		),
		reindexed AS (
			SELECT
				shuffled.id,
				CASE
					WHEN shuffled.is_thawed = 1 THEN (SELECT total FROM blue_count) + shuffled.group_index
					ELSE shuffled.group_index
				END AS new_index
			FROM shuffled
		)
		UPDATE cards
		SET pile_index = (
			SELECT reindexed.new_index
			FROM reindexed
			WHERE reindexed.id = cards.id
		)
		WHERE zone = ?
	`, ZoneFrozen, ZoneFrozen, ZoneFrozen)
	return err
}

func setFrozenCardThawed(id int, isThawed bool) error {
	if isThawed {
		_, err := db.Exec(`
			UPDATE cards
			SET is_thawed = 1,
				pile_index = (SELECT COALESCE(MIN(pile_index), 0) - 1 FROM cards WHERE zone = ? AND is_thawed = 1)
			WHERE id = ? AND zone = ?
		`, ZoneFrozen, id, ZoneFrozen)
		return err
	}

	_, err := db.Exec(`
		UPDATE cards
		SET is_thawed = 0
		WHERE id = ? AND zone = ?
	`, id, ZoneFrozen)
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

func loadActionSettings() (ActionSettings, error) {
	var (
		drawEnabledValue    int
		shuffleEnabledValue int
		hideBlastCardsValue int
	)

	err := db.QueryRow(`
		SELECT draw_enabled, shuffle_enabled, hide_blast_cards
		FROM app_settings
		WHERE id = 1
	`).Scan(&drawEnabledValue, &shuffleEnabledValue, &hideBlastCardsValue)
	if err != nil {
		return ActionSettings{}, err
	}

	return ActionSettings{
		DrawEnabled:    drawEnabledValue == 1,
		ShuffleEnabled: shuffleEnabledValue == 1,
		HideBlastCards: hideBlastCardsValue == 1,
	}, nil
}

func updateActionSetting(action string, enabled bool) error {
	switch action {
	case boardActionDraw:
		_, err := db.Exec(`
			UPDATE app_settings
			SET draw_enabled = ?
			WHERE id = 1
		`, boolToSQLiteInt(enabled))
		return err
	case boardActionShuffle:
		_, err := db.Exec(`
			UPDATE app_settings
			SET shuffle_enabled = ?
			WHERE id = 1
		`, boolToSQLiteInt(enabled))
		return err
	case "hide-blast-cards":
		_, err := db.Exec(`UPDATE app_settings SET hide_blast_cards = ? WHERE id = 1`, boolToSQLiteInt(enabled))
		return err
	default:
		return sql.ErrNoRows
	}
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
		return ZoneFrozen, current == ZoneField || current == ZoneHand
	case "recover":
		return ZoneHand, current == ZoneDiscard || current == ZoneFrozen
	default:
		return "", false
	}
}

type rowCardScanner interface {
	Scan(dest ...any) error
}

func scanCard(scanner rowCardScanner, card *Card) error {
	var thawedValue, droppedValue, foilValue int
	if err := scanner.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Link, &card.Zone, &thawedValue, &droppedValue, &foilValue); err != nil {
		return err
	}
	card.IsThawed = thawedValue == 1
	card.IsDropped = droppedValue == 1
	card.IsFoil = foilValue == 1
	return nil
}

func scanCardWithPileIndex(scanner rowCardScanner, card *Card) error {
	var (
		thawedValue  int
		droppedValue int
		missingValue int
		foilValue    int
	)
	if err := scanner.Scan(&card.ID, &card.Title, &card.Kind, &card.Icon, &card.ImageURL, &card.Link, &card.Zone, &thawedValue, &droppedValue, &missingValue, &card.PileIndex, &foilValue); err != nil {
		return err
	}
	card.IsThawed = thawedValue == 1
	card.IsDropped = droppedValue == 1
	card.IsMissing = missingValue == 1
	card.IsFoil = foilValue == 1
	return nil
}

func orderFrozenCards(cards []Card) []Card {
	if len(cards) <= 1 {
		return cards
	}

	thawed := make([]Card, 0, len(cards))
	frozen := make([]Card, 0, len(cards))
	for _, card := range cards {
		if card.IsThawed {
			thawed = append(thawed, card)
			continue
		}
		frozen = append(frozen, card)
	}

	ordered := make([]Card, 0, len(cards))
	ordered = append(ordered, thawed...)
	ordered = append(ordered, frozen...)
	return ordered
}

func boolToSQLiteInt(value bool) int {
	if value {
		return 1
	}
	return 0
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
	case "misc", "other":
		return "misc"
	default:
		return ""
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
	case "misc":
		return "🧩"
	default:
		return ""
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

func looksLikeExternalURL(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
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

func parsePositiveInt(raw string) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value <= 0 {
		return 0
	}
	return value
}

func normalizeCardMedia(card *Card) {
	if card == nil {
		return
	}

	if normalizedKind := normalizeKind(card.Kind); normalizedKind != "" {
		card.Kind = normalizedKind
	}

	if card.ImageURL == "" && looksLikeImageURL(card.Icon) {
		card.ImageURL = card.Icon
		card.Icon = defaultIconForKind(card.Kind)
	}
}
