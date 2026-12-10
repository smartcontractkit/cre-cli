package main

import (
	"log"
	"os"

	"github.com/smartcontractkit/cre-cli/cmd/generate-bindings/solana"
)

func main() {
	_, err := solana.GenerateBindingsTS(os.Args[1], "enum_fixture", os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
}
