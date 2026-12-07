//go:build !darwin && !windows

package main

import "log"

func main() {
	log.Fatal("stems runs on macOS and Windows")
}
