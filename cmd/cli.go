package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/backend/internal/user"
	"github.com/Template7/common/logger"
	"github.com/casbin/casbin/v3/persist"
	"github.com/redis/go-redis/v9"
	"golang.org/x/term"
	"gorm.io/gorm"
)

// Cli is what the one-off commands need: the services, without the HTTP server.
type Cli struct {
	users         user.Service
	sqlCore       *gorm.DB
	cacheCore     *redis.Client
	policyWatcher persist.Watcher
	log           *logger.Logger
}

func NewCli(users user.Service, sqlCore *gorm.DB, cacheCore *redis.Client, policyWatcher persist.Watcher, log *logger.Logger) *Cli {
	return &Cli{users: users, sqlCore: sqlCore, cacheCore: cacheCore, policyWatcher: policyWatcher, log: log}
}

func (c *Cli) Close() {
	c.policyWatcher.Close()
	_ = c.cacheCore.Close()
	if sqlDb, err := c.sqlCore.DB(); err == nil {
		_ = sqlDb.Close()
	}
}

const usage = `usage:
  backend                                 run the server
  backend create-admin --username NAME    create the one admin account; the password is
                                          prompted for, or read from the first line of stdin
`

// runCommand runs the command named in args and returns the exit status.
func runCommand(args []string) int {
	switch args[0] {
	case "create-admin":
		return createAdmin(args[1:])
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
}

func createAdmin(args []string) int {
	fs := flag.NewFlagSet("create-admin", flag.ContinueOnError)
	username := fs.String("username", "", "admin username (3-64 characters)")
	if err := fs.Parse(args); err != nil || *username == "" || fs.NArg() > 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	password, err := readPassword(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "create-admin:", err)
		return 1
	}

	cli := InitializeCli()
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	userId, err := cli.users.CreateAdmin(ctx, *username, password)
	if err != nil {
		fmt.Fprintln(os.Stderr, "create-admin:", describe(err))
		return 1
	}
	fmt.Printf("admin %q created (id %s)\n", *username, userId)
	return 0
}

// readPassword prompts twice on a terminal, else reads the first line of in
// (for scripts: `printf '%s\n' "$PW" | backend create-admin ...`).
func readPassword(in *os.File) (string, error) {
	fd := int(in.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	ask := func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	first, err := ask("Password: ")
	if err != nil {
		return "", err
	}
	again, err := ask("Repeat password: ")
	if err != nil {
		return "", err
	}
	if first != again {
		return "", errors.New("passwords don't match")
	}
	return first, nil
}

// describe makes service errors readable on a terminal.
func describe(err error) string {
	if e, ok := t7Error.ToT7Error(err); ok {
		if e.Detail != "" {
			return e.Message + ": " + e.Detail
		}
		return e.Message
	}
	return err.Error()
}
