package main

import (
	"os"

	"github.com/RPCU/tally/cmd"
)

func main() {
	os.Exit(cmd.Execute(os.Args[1:]))
}
