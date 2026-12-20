package main

type Zone string

const (
	ZoneDeck    Zone = "deck"
	ZoneHand    Zone = "hand"
	ZoneField   Zone = "field"
	ZoneDiscard Zone = "discard"
	ZoneFrozen  Zone = "frozen"
	ZoneBlast   Zone = "blast"
)

type Card struct {
	ID               int
	Title            string
	Kind             string
	Icon             string
	ImageURL         string
	Link             string
	Zone             Zone
	PileIndex        int
	IsThawed         bool
	IsDropped        bool
	IsMissing        bool
	IsFoil           bool
	ThawedStackIndex int
	ThawedStackCount int
}

type ZoneData struct {
	Cards   []Card
	Preview []Card
}

type BoardData struct {
	Deck                ZoneData
	Hand                ZoneData
	Field               ZoneData
	Blast               ZoneData
	Discard             ZoneData
	Frozen              ZoneData
	ThawedPreview       []Card
	FrozenPreview       []Card
	FrozenCardCount     int
	FrozenBackSlots     []int
	HandPlaceholderPos  []int
	FieldPlaceholderPos []int
	IsDeckEmpty         bool
	IsHandFull          bool
	IsFieldFull         bool
	DrawEnabled         bool
	ShuffleEnabled      bool
	HideBlastCards      bool
}
