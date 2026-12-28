package main

// twinnel controller …: how to reach mihomo's external controller, for
// desktop widgets and scripts. The helper's secret store is root-only; the
// helper answers for it (controller.credentials) to the peers it accepts.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/l3ony2k/twinnel/core/rpc"
)

func init() {
	register("controller", "mihomo's external controller: credentials (address and secret, for widgets and scripts)", runController)
}

const controllerUsage = `usage: twinnel controller credentials [--json]

credentials prints the address and the secret of mihomo's external
controller, as the helper knows them. It fails when the helper does not
answer or when another program's mihomo holds the address. The output holds
the secret: read it from a pipe, never put it in a log or a command line.
Ask again when the controller answers 401: the secret was changed.

`

func runController(args []string) error {
	fs, cf := newFlagSet("controller", controllerUsage)
	pos, done, err := parse(fs, args)
	if done || err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "credentials" {
		fs.Usage()
		return errors.New("controller: unknown or missing subcommand")
	}
	ctx, cancel := context.WithTimeout(context.Background(), cf.timeout)
	defer cancel()
	return controllerCredentials(ctx, cf)
}

func controllerCredentials(ctx context.Context, cf *clientFlags) error {
	t := controllerFor(ctx, cf.socket, "")
	if t.Source == controllerFromApp {
		// app.json is a guess, and may be stale: no answer is better. Ask
		// again for the reason (not running, not allowed, too old).
		var c rpc.ControllerCredentials
		if err := helperAsk(ctx, cf.socket, rpc.MethodControllerCredentials, nil, &c); err != nil {
			return err
		}
		return errors.New("the helper did not say where mihomo's controller is: try again")
	}
	// The secret is for Twinnel's mihomo, not for whoever holds its address.
	if err := t.writable(); err != nil {
		return err
	}
	if cf.json {
		return json.NewEncoder(stdout).Encode(rpc.ControllerCredentials{Controller: t.Controller, Secret: t.Secret})
	}
	fmt.Fprintf(stdout, "controller: %s\n", t.Controller)
	if t.Secret == "" {
		fmt.Fprintln(stdout, "secret:     (none)")
	} else {
		fmt.Fprintf(stdout, "secret:     %s\n", t.Secret)
	}
	return nil
}
