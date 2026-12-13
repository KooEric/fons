// Command fons-snowflake is the Snowflake driver plugin for fons. fons starts it for each
// query on a snowflake source; it is not meant to be run by hand. Keeping the Snowflake
// driver here keeps the fons binary small and quick to start.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	_ "github.com/snowflakedb/gosnowflake/v2" // registers "snowflake"

	"github.com/Meerkatia/fons/internal/plugin"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 {
		fmt.Printf("fons-snowflake %s: the Snowflake plugin for fons; fons runs it for you\n", version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := plugin.Serve(ctx, "snowflake", os.Stdin, os.Stdout); err != nil {
		os.Exit(2)
	}
}
