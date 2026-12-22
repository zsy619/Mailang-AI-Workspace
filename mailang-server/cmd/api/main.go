package main

import (
	"log"

	"github.com/mailang/mailang-server/internal/app"
)

func main() {
	if err := app.Run(); err != nil {
		log.Fatalf("[mailang] server exited: %v", err)
	}
}
