package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"hb/internal/cmd"
	"hb/internal/ui"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := cmd.NewRoot().ExecuteContext(ctx)
	if err != nil {
		u := ui.For(os.Stderr)
		fmt.Fprintln(os.Stderr, u.Bad("错误：")+err.Error())
	}
	cmd.TellUpdate()
	if err != nil {
		os.Exit(1)
	}
}
