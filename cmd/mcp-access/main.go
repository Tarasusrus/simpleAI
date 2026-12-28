package main

import (
	"errors"
	"fmt"
	"os"

	"simpleAI/internal/mcpaccess"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if os.Geteuid() == 0 {
		return errors.New("run as the simpleAI service user")
	}
	store := mcpaccess.Store{Dir: mcpaccess.DirFromEnv()}
	switch {
	case len(args) == 2 && args[0] == "add":
		password, err := store.Add(args[1])
		if err != nil {
			return err
		}
		fmt.Println(password)
	case len(args) == 1 && args[0] == "list":
		people, err := store.List()
		if err != nil {
			return err
		}
		for _, person := range people {
			fmt.Println(person.Login)
		}
	case len(args) == 2 && args[0] == "revoke":
		return store.Revoke(args[1])
	default:
		return errors.New("usage: mcp-access add <login> | list | revoke <login>")
	}
	return nil
}
