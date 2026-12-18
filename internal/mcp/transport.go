// Package mcp wraps the official Model Context Protocol Go SDK behind Organon's
// transport abstraction, exposing all 15 work-graph tools and 5 read-only resources.
package mcp

import (
	"context"
	"io"
	"net/http"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Transport abstracts an MCP server transport (stdio, custom IO streams, or Streamable HTTP).
type Transport interface {
	Serve(ctx context.Context, srv *Server) error
}

// StdioTransport serves MCP JSON-RPC 2.0 over process os.Stdin and os.Stdout.
type StdioTransport struct{}

// Serve runs the MCP server over standard input and output until EOF or ctx cancellation.
func (StdioTransport) Serve(ctx context.Context, srv *Server) error {
	return srv.sdk.Run(ctx, &sdkmcp.StdioTransport{})
}

// IOTransport serves MCP JSON-RPC 2.0 over arbitrary reader/writer streams (ideal for tests and pipes).
type IOTransport struct {
	Stdin  io.Reader
	Stdout io.Writer
}

// Serve runs the MCP server over t.Stdin and t.Stdout until EOF or ctx cancellation.
func (t IOTransport) Serve(ctx context.Context, srv *Server) error {
	rc, ok := t.Stdin.(io.ReadCloser)
	if !ok {
		rc = io.NopCloser(t.Stdin)
	}
	wc, ok := t.Stdout.(io.WriteCloser)
	if !ok {
		wc = nopWriteCloser{Writer: t.Stdout}
	}
	return srv.sdk.Run(ctx, &sdkmcp.IOTransport{
		Reader: rc,
		Writer: wc,
	})
}

type nopWriteCloser struct {
	io.Writer
}

func (nopWriteCloser) Close() error {
	return nil
}

// Serve runs srv over the provided Transport implementation.
func (s *Server) Serve(ctx context.Context, t Transport) error {
	return t.Serve(ctx, s)
}

// RunStdio serves MCP JSON-RPC 2.0 over os.Stdin and os.Stdout.
func (s *Server) RunStdio(ctx context.Context) error {
	return s.Serve(ctx, StdioTransport{})
}

// ServeStdio serves MCP JSON-RPC 2.0 over the provided stdin/stdout streams.
func (s *Server) ServeStdio(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	return s.Serve(ctx, IOTransport{Stdin: stdin, Stdout: stdout})
}

// StreamableHTTPHandler returns an http.Handler implementing the MCP Streamable HTTP transport.
func (s *Server) StreamableHTTPHandler() http.Handler {
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server {
		return s.sdk
	}, &sdkmcp.StreamableHTTPOptions{})
}
