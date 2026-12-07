//go:build e2e

package harness

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
)

// FaultProxy is a real HTTP proxy that can inject S3 request failures.
type FaultProxy struct {
	server   *httptest.Server
	denyList atomic.Bool
}

// FaultProxyArgs holds the proxy target.
type FaultProxyArgs struct {
	TargetEndpoint string
}

// StartFaultProxy starts an HTTP proxy in front of an S3-compatible endpoint.
func StartFaultProxy(args FaultProxyArgs) (*FaultProxy, error) {
	target, err := url.Parse(args.TargetEndpoint)
	if err != nil {
		return nil, fmt.Errorf("parse proxy target: %w", err)
	}

	reverse := httputil.NewSingleHostReverseProxy(target)
	director := reverse.Director
	reverse.Director = func(request *http.Request) {
		host := request.Host
		director(request)
		request.Host = host
	}

	proxy := &FaultProxy{}
	proxy.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if proxy.denyList.Load() && request.URL.Query().Get("list-type") == "2" {
			http.Error(writer, "list denied by e2e fault proxy", http.StatusForbidden)
			return
		}
		reverse.ServeHTTP(writer, request)
	}))
	return proxy, nil
}

// Endpoint returns the proxy base URL.
func (p *FaultProxy) Endpoint() string {
	return p.server.URL
}

// DenyList enables or disables ListObjectsV2 failures.
func (p *FaultProxy) DenyList(deny bool) {
	p.denyList.Store(deny)
}

// Close stops the proxy.
func (p *FaultProxy) Close() {
	p.server.Close()
}
