package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"synccat/agent/internal/syncthing"
)

var appVersion = "dev"
var engineVersion = "unlocked"

type response struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

func run(ctx context.Context, manager *syncthing.Manager, input io.Reader, output io.Writer) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan []byte, 8)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			line := append([]byte(nil), scanner.Bytes()...)
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	_ = manager.Start(ctx)
	enc := json.NewEncoder(output)
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-lines:
			if !ok {
				return
			}
			var req syncthing.Request
			result := response{}
			if json.Unmarshal(line, &req) != nil {
				result.Error = "无效的应用请求。"
			} else {
				data, err := manager.Action(ctx, req)
				if err != nil {
					result.Error = err.Error()
				} else {
					result.OK = true
					result.Data = data
				}
			}
			if enc.Encode(result) != nil {
				return
			}
		}
	}
}
func main() {
	binary := flag.String("engine", "", "official Syncthing executable")
	data := flag.String("data", "", "SyncCat application data")
	flag.Parse()
	manager, err := syncthing.New(*binary, *data, appVersion, engineVersion)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer manager.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	run(ctx, manager, os.Stdin, os.Stdout)
}
