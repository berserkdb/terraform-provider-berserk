package provider

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/berserkdb/terraform-provider-berserk/internal/metapb"
)

const grpcMount = "/api/grpc"

type client struct {
	manager   string
	databases metapb.DatabaseServiceClient
	tables    metapb.TableServiceClient
	pipelines metapb.IngestPipelineServiceClient
	tokens    metapb.IngestTokenServiceClient
}

type gateway struct {
	target string
	prefix string
	secure bool
}

// parseEndpoint follows the CLI: the gRPC mount sits under the endpoint's own
// path, so a tenant path such as https://host/acme is kept, and a trailing
// /api/grpc is taken as the mount itself.
func parseEndpoint(endpoint string) (gateway, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return gateway{}, fmt.Errorf("endpoint %q is not a URL: %w", endpoint, err)
	}
	var port string
	switch u.Scheme {
	case "https":
		port = "443"
	case "http":
		port = "80"
	default:
		return gateway{}, fmt.Errorf("endpoint %q must start with https:// or http://", endpoint)
	}
	if u.Hostname() == "" {
		return gateway{}, fmt.Errorf("endpoint %q names no host", endpoint)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return gateway{}, fmt.Errorf("endpoint %q must be a scheme, a host and an optional path", endpoint)
	}
	if u.Port() != "" {
		port = u.Port()
	}
	base := strings.TrimRight(u.EscapedPath(), "/")
	base = strings.TrimRight(strings.TrimSuffix(base, grpcMount), "/")
	return gateway{
		target: net.JoinHostPort(u.Hostname(), port),
		prefix: base + grpcMount,
		secure: u.Scheme == "https",
	}, nil
}

func newClient(endpoint, token, manager, version string) (*client, error) {
	gw, err := parseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	creds := insecure.NewCredentials()
	if gw.secure {
		creds = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	}
	conn, err := grpc.NewClient(gw.target,
		grpc.WithTransportCredentials(creds),
		grpc.WithUserAgent("terraform-provider-berserk/"+version),
		grpc.WithUnaryInterceptor(gatewayInterceptor(gw.prefix, token)),
	)
	if err != nil {
		return nil, fmt.Errorf("connecting to %s: %w", endpoint, err)
	}
	return &client{
		manager:   manager,
		databases: metapb.NewDatabaseServiceClient(conn),
		tables:    metapb.NewTableServiceClient(conn),
		pipelines: metapb.NewIngestPipelineServiceClient(conn),
		tokens:    metapb.NewIngestTokenServiceClient(conn),
	}, nil
}

func gatewayInterceptor(prefix, token string) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
		return invoker(ctx, prefix+method, req, reply, cc, opts...)
	}
}

func isNotFound(err error) bool {
	return status.Code(err) == codes.NotFound
}

func addRPCError(diags *diag.Diagnostics, summary string, err error) {
	diags.AddError(summary, describeRPCError(err))
}

func describeRPCError(err error) string {
	s, ok := status.FromError(err)
	if !ok {
		return err.Error()
	}
	switch s.Code() {
	case codes.Unauthenticated:
		return "Berserk did not accept the token: " + s.Message()
	case codes.PermissionDenied:
		return "The token's account is not allowed to do this: " + s.Message()
	case codes.Unavailable:
		return "Berserk could not be reached: " + s.Message()
	}
	for _, detail := range s.Details() {
		if refusal, ok := detail.(*metapb.QueryRefusal); ok && refusal.GetRendered() != "" {
			return s.Message() + "\n\n" + refusal.GetRendered()
		}
	}
	return s.Message()
}

// nameTakenHint explains a create refused as AlreadyExists.
func nameTakenHint[T deletable](err error, kind, name string, listWithDeleted func() ([]T, error)) string {
	if status.Code(err) != codes.AlreadyExists {
		return ""
	}
	items, listErr := listWithDeleted()
	if listErr != nil {
		return ""
	}
	if holder := nameHolder(items, kind, name); holder != "" {
		return "\n\n" + holder
	}
	return ""
}

// nameHolder says which object holds name, or returns "" when none does. A
// deleted object keeps its name until it is purged, so the holder may not be
// visible.
func nameHolder[T deletable](items []T, kind, name string) string {
	holder, ok := findByName(items, name)
	sameTo := ""
	if !ok {
		if holder, ok = findCaseVariant(items, name); !ok {
			return ""
		}
		sameTo = fmt.Sprintf(" Berserk may take %q for the same name, since it compares the case of letters outside A to Z by the locale of its database.", name)
	}
	tombstone := holder.GetTombstone()
	if tombstone == nil {
		return fmt.Sprintf("The %[1]s %[2]q exists.%[3]s A deleted %[1]s keeps its name until Berserk purges it after its restore window, "+
			"so the name stays taken when the plan replaces that %[1]s too, as `-replace` or a tainted resource does. "+
			"Give the new %[1]s another name, or import the existing one to manage it here.", kind, holder.GetName(), sameTo)
	}
	until := time.Unix(0, tombstone.GetDeleteAtUnixNs()).UTC().Format(time.RFC3339)
	return fmt.Sprintf("A deleted %s named %q holds the name until it is purged, no earlier than %s.%s Restore it with `bzrk %s restore` and import it, choose another name, or wait.",
		kind, holder.GetName(), until, sameTo, strings.ReplaceAll(kind, " ", "-"))
}

// findCaseVariant finds an object whose name differs from name only in the
// case of letters outside A to Z.
func findCaseVariant[T named](items []T, name string) (T, bool) {
	for _, item := range items {
		if compareNames(item.GetName(), name) == unclearName {
			return item, true
		}
	}
	var zero T
	return zero, false
}

type named interface {
	GetId() string
	GetName() string
}

type deletable interface {
	named
	GetTombstone() *metapb.Tombstone
}

func findByID[T named](items []T, id string) (T, bool) {
	for _, item := range items {
		if item.GetId() == id {
			return item, true
		}
	}
	var zero T
	return zero, false
}

func findByName[T named](items []T, name string) (T, bool) {
	for _, item := range items {
		if compareNames(item.GetName(), name) == sameName {
			return item, true
		}
	}
	var zero T
	return zero, false
}

func findByIDOrName[T named](items []T, key string) (T, bool) {
	if item, ok := findByID(items, key); ok {
		return item, true
	}
	return findByName(items, key)
}

func (c *client) listDatabases(ctx context.Context, includeDeleted bool) ([]*metapb.Database, error) {
	resp, err := c.databases.ListDatabases(ctx, &metapb.ListDatabasesRequest{IncludeDeleted: includeDeleted})
	return resp.GetItems(), err
}

func (c *client) listTables(ctx context.Context, databaseID string, includeDeleted bool) ([]*metapb.Table, error) {
	resp, err := c.tables.ListTables(ctx, &metapb.ListTablesRequest{DatabaseId: databaseID, IncludeDeleted: includeDeleted})
	return resp.GetItems(), err
}

func (c *client) listPipelines(ctx context.Context, includeDeleted bool) ([]*metapb.IngestPipelineInfo, error) {
	resp, err := c.pipelines.ListIngestPipelines(ctx, &metapb.ListIngestPipelinesRequest{IncludeDeleted: includeDeleted})
	return resp.GetPipelines(), err
}

func (c *client) listTokens(ctx context.Context, includeDeleted bool) ([]*metapb.IngestTokenInfo, error) {
	resp, err := c.tokens.ListIngestTokens(ctx, &metapb.ListIngestTokensRequest{IncludeDeleted: includeDeleted})
	return resp.GetTokens(), err
}
