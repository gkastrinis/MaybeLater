package main

type Zone string

const (
	ZoneDeck    Zone = "deck"
	ZoneHand    Zone = "hand"
	ZoneField   Zone = "field"
	ZoneDiscard Zone = "discard"
	ZoneFrozen  Zone = "frozen"
)

type Card struct {
	ID       int
	Title    string
	Kind     string
	Icon     string
	ImageURL string
	Zone     Zone
}

type ZoneData struct {
	Name    string
	Label   string
	Cards   []Card
	Preview []Card
}

type BoardData struct {
	Deck                   ZoneData
	Hand                   ZoneData
	Field                  ZoneData
	Discard                ZoneData
	Frozen                 ZoneData
	HandPlaceholderPos     []int
	FieldPlaceholderBadges []string
	IsDeckEmpty            bool
	IsHandFull             bool
	IsFieldFull            bool
}
