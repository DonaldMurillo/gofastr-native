//go:build !darwin && !windows

package main

import "log"

func main() {
	log.Fatal("playstems runs on macOS and Windows")
}
