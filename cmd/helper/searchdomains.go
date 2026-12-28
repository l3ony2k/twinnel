package main

import (
	"context"

	"github.com/l3ony2k/twinnel/core/health"
)

// searchDomains reads the DNS search domains from the platform's resolver
// configuration (read-only), for Engine.SearchDomains.
func searchDomains(env func() health.Env) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		rs, err := env().Resolvers(ctx)
		return health.SearchDomains(rs), err
	}
}
