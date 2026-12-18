package provider

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/berserkdb/terraform-provider-berserk/internal/metapb"
)

func TestParseEndpoint(t *testing.T) {
	cases := []struct {
		endpoint string
		want     gateway
	}{
		{"https://berserk.example.com", gateway{"berserk.example.com:443", "/api/grpc", true}},
		{"https://berserk.example.com/", gateway{"berserk.example.com:443", "/api/grpc", true}},
		{" https://berserk.example.com ", gateway{"berserk.example.com:443", "/api/grpc", true}},
		{"https://berserk.example.com/acme", gateway{"berserk.example.com:443", "/acme/api/grpc", true}},
		{"https://berserk.example.com/acme/", gateway{"berserk.example.com:443", "/acme/api/grpc", true}},
		{"https://berserk.example.com/acme/api/grpc", gateway{"berserk.example.com:443", "/acme/api/grpc", true}},
		{"https://berserk.example.com/api/grpc/", gateway{"berserk.example.com:443", "/api/grpc", true}},
		{"https://berserk.example.com/xapi/grpc", gateway{"berserk.example.com:443", "/xapi/grpc/api/grpc", true}},
		{"https://berserk.example.com:8443", gateway{"berserk.example.com:8443", "/api/grpc", true}},
		{"http://127.0.0.1:9500", gateway{"127.0.0.1:9500", "/api/grpc", false}},
		{"http://localhost", gateway{"localhost:80", "/api/grpc", false}},
		{"http://[::1]:9500/t", gateway{"[::1]:9500", "/t/api/grpc", false}},
	}
	for _, c := range cases {
		got, err := parseEndpoint(c.endpoint)
		if err != nil {
			t.Errorf("parseEndpoint(%q): %v", c.endpoint, err)
			continue
		}
		if got != c.want {
			t.Errorf("parseEndpoint(%q) = %+v, want %+v", c.endpoint, got, c.want)
		}
	}
}

func TestParseEndpointRefuses(t *testing.T) {
	for _, endpoint := range []string{
		"",
		"berserk.example.com",
		"berserk.example.com:443",
		"grpc://berserk.example.com",
		"https://",
		"https://user:secret@berserk.example.com",
		"https://berserk.example.com?tenant=acme",
		"https://berserk.example.com#acme",
	} {
		if got, err := parseEndpoint(endpoint); err == nil {
			t.Errorf("parseEndpoint(%q) = %+v, want an error", endpoint, got)
		}
	}
}

func TestGatewayInterceptor(t *testing.T) {
	var method string
	var md metadata.MD
	invoker := func(ctx context.Context, m string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		method = m
		md, _ = metadata.FromOutgoingContext(ctx)
		return nil
	}
	err := gatewayInterceptor("/acme/api/grpc", "bz_sp_test")(context.Background(), "/meta.DatabaseService/ListDatabases", nil, nil, nil, invoker)
	if err != nil {
		t.Fatal(err)
	}
	if want := "/acme/api/grpc/meta.DatabaseService/ListDatabases"; method != want {
		t.Errorf("method = %q, want %q", method, want)
	}
	if got := md.Get("authorization"); len(got) != 1 || got[0] != "Bearer bz_sp_test" {
		t.Errorf("authorization = %q, want one Bearer bz_sp_test", got)
	}
}

func TestNameTakenHint(t *testing.T) {
	taken := status.Error(codes.AlreadyExists, "the name is taken")
	purgeAt := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	databases := []*metapb.Database{
		{Id: "d1", Name: "App", Tombstone: &metapb.Tombstone{DeleteAtUnixNs: purgeAt.UnixNano()}},
		{Id: "d2", Name: "logs"},
		{Id: "d3", Name: "CAFÉ"},
	}
	list := func() ([]*metapb.Database, error) { return databases, nil }
	cases := []struct {
		err  error
		kind string
		name string
		want string
	}{
		{taken, "database", "app", "\n\nA deleted database named \"App\" holds the name until it is purged, no earlier than 2026-12-22T10:00:00Z. Restore it with `bzrk database restore` and import it, choose another name, or wait."},
		{taken, "ingest token", "app", "\n\nA deleted ingest token named \"App\" holds the name until it is purged, no earlier than 2026-12-22T10:00:00Z. Restore it with `bzrk ingest-token restore` and import it, choose another name, or wait."},
		{taken, "database", "LOGS", "\n\nThe database \"logs\" exists. A deleted database keeps its name until Berserk purges it after its restore window, so the name stays taken when the plan replaces that database too, as `-replace` or a tainted resource does. Give the new database another name, or import the existing one to manage it here."},
		{taken, "database", "café", "\n\nThe database \"CAFÉ\" exists. Berserk may take \"café\" for the same name, since it compares the case of letters outside A to Z by the locale of its database. A deleted database keeps its name until Berserk purges it after its restore window, so the name stays taken when the plan replaces that database too, as `-replace` or a tainted resource does. Give the new database another name, or import the existing one to manage it here."},
		{taken, "database", "cafe", ""},
		{taken, "database", "other", ""},
		{status.Error(codes.InvalidArgument, "bad name"), "database", "app", ""},
	}
	for _, c := range cases {
		if got := nameTakenHint(c.err, c.kind, c.name, list); got != c.want {
			t.Errorf("nameTakenHint(%v, %q, %q) = %q, want %q", c.err, c.kind, c.name, got, c.want)
		}
	}
}
