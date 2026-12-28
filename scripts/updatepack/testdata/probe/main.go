// Command probe is a stand-in for Twinnel in TestAppInstallsUpdate: it
// updates itself with MyGo's updater and exits.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !mygo.Updater.Enabled() {
		fmt.Println("disabled")
		os.Exit(1)
	}
	up, err := mygo.Updater.Check(ctx)
	if err == nil && up == nil {
		fmt.Println("up to date")
		return
	}
	if err == nil {
		err = up.Install(ctx, nil)
	}
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	fmt.Println("installed", up.Version)
}
