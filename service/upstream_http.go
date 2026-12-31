/*
Copyright (C) 2023-2026 QuantumNous
Copyright (C) 2026 CubeRouter

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package service

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"

	"github.com/gin-gonic/gin"
)

// UpstreamHTTPClient gives ordinary HTTP and SDK dispatches the same
// no-replay boundary without changing cached clients or their transports.
type UpstreamHTTPClient struct {
	Context *gin.Context
	Client  *http.Client
}

func (u UpstreamHTTPClient) Do(req *http.Request) (*http.Response, error) {
	client := *u.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	c := u.Context
	MarkUpstreamAttempted(c)
	a := currentUpstreamAttempt(c)
	var acquiring, connected atomic.Bool
	if a != nil {
		// Trace hooks can outlive Do. Never capture a Gin context here.
		trace := &httptrace.ClientTrace{
			GetConn: func(string) { acquiring.Store(true) },
			GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
		}
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
		// A replayable body is useful for explicit, budgeted failover, but
		// a transport cannot independently decide to resubmit paid work.
		req.GetBody = nil
		if req.Body == nil || req.Body == http.NoBody {
			// net/http can replay a bodyless request even without GetBody:
			// HTTP/1 on a reused connection and HTTP/2 on a refused stream.
			// Keep the proxy, dialer and TLS settings, but use a fresh,
			// single-use HTTP/1 connection without changing shared pools.
			rt := client.Transport
			if rt == nil {
				rt = http.DefaultTransport
			}
			if shards, ok := rt.(*shardedRoundTripper); ok {
				rt = shards.shards[shards.pickShard(originKey(req))]
			}
			if base, ok := rt.(*http.Transport); ok {
				single := base.Clone()
				single.Protocols = nil
				applyHTTP1Force(single)
				single.DisableKeepAlives = true
				client.Transport = single
			}
		}
	}
	resp, err := client.Do(req)
	if resp != nil {
		RecordUpstreamResponse(c, resp)
	}
	if err != nil && resp == nil && a != nil && a.dispatches == 1 && acquiring.Load() && !connected.Load() {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			a.Evidence = "not_sent"
			a.Cost = new(float64)
			a.CostSource = "no_execution"
		}
	}
	return resp, err
}
