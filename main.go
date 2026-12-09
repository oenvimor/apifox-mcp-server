package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"os/signal"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	path := os.Getenv("APIFOX_CLI_PATH")
	if path == "" {
		path = "apifox"
	}
	binary, err := exec.LookPath(path)
	if err != nil {
		log.Fatalf("找不到 Apifox CLI，请安装 apifox-cli 或设置 APIFOX_CLI_PATH：%v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := newServer(cli{binary: binary}).Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
