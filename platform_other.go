//go:build !darwin || !cgo

package main

import (
	"errors"

	"github.com/adrianliechti/go-shell"
)

func attach(uintptr) {}
func resume()        {}
func run(shell.Options) error {
	return errors.New("Teams requires macOS 26 or later with cgo and WebKit")
}
