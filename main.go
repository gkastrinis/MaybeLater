package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
)

func main() {
	if err := InitDB(); err != nil {
		log.Fatal(err)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	http.HandleFunc("/", Home)
	http.HandleFunc("/cards", CardsBoard)
	http.HandleFunc("/card/new", NewCardModal)
	http.HandleFunc("/card/edit", EditCard)
	http.HandleFunc("/cards/add", AddCard)
	http.HandleFunc("/deck/view", ViewDeck)
	http.HandleFunc("/deck/draw", DeckDraw)
	http.HandleFunc("/deck/shuffle", DeckShuffle)
	http.HandleFunc("/discard/view", ViewDiscardPile)
	http.HandleFunc("/discard/shuffle", DiscardShuffle)
	http.HandleFunc("/freeze/view", ViewFreezePile)
	http.HandleFunc("/freeze/shuffle", FreezeShuffle)
	http.HandleFunc("/stats/view", ViewStats)
	http.HandleFunc("/card/move", MoveCard)
	http.HandleFunc("/card/delete", DeleteCard)
	http.HandleFunc("/card/link", UpdateCardLink)
	http.HandleFunc("/card/art", UpdateCardArt)
	http.HandleFunc("/card/foil", ToggleCardFoil)
	http.HandleFunc("/blast/add", AddBlastCard)
	http.HandleFunc("/settings/board-action", ToggleBoardAction)

	http.Handle(
		"/static/",
		http.StripPrefix(
			"/static/",
			http.FileServer(http.Dir("static")),
		),
	)

	addr := fmt.Sprintf(":%s", port)
	log.Printf("Listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}
