package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/grpc"

	"github.com/berserkdb/terraform-provider-berserk/internal/metapb"
)

func TestImportState(t *testing.T) {
	ctx := context.Background()
	c := &client{
		databases: fakeDatabases{items: []*metapb.Database{{Id: "d1", Name: "system", System: true}, {Id: "d2", Name: "app"}}},
		tables:    fakeTables{items: []*metapb.Table{{Id: "t1", Name: "logs", System: true}, {Id: "t2", Name: "events"}}},
		pipelines: fakePipelines{items: []*metapb.IngestPipelineInfo{{Id: "p1", Name: "system", System: true}, {Id: "p2", Name: "app"}}},
		tokens:    fakeTokens{items: []*metapb.IngestTokenInfo{{Id: "k1", Name: "system-k1", System: true}, {Id: "k2", Name: "app"}}},
	}
	cases := []struct {
		resource resource.ResourceWithImportState
		id       string
		want     string
	}{
		{&databaseResource{client: c}, "APP", "d2"},
		{&databaseResource{client: c}, "d2", "d2"},
		{&databaseResource{client: c}, "system", "System database cannot be imported"},
		{&databaseResource{client: c}, "other", "Database not found"},
		{&tableResource{client: c}, "app/events", "t2"},
		{&tableResource{client: c}, "app/logs", "System table cannot be imported"},
		{&tableResource{client: c}, "app", "Invalid import id"},
		{&ingestPipelineResource{client: c}, "app", "p2"},
		{&ingestPipelineResource{client: c}, "system", "System ingest pipeline cannot be imported"},
		{&ingestTokenResource{client: c}, "app", "k2"},
		{&ingestTokenResource{client: c}, "system-k1", "System ingest token cannot be imported"},
	}
	for _, tc := range cases {
		got, err := importState(ctx, tc.resource, tc.id)
		if err != nil {
			t.Fatalf("importing %T %q: %v", tc.resource, tc.id, err)
		}
		if got != tc.want {
			t.Errorf("importing %T %q = %q, want %q", tc.resource, tc.id, got, tc.want)
		}
	}
}

// importState returns the id an import records, or the summary of its first error.
func importState(ctx context.Context, r resource.ResourceWithImportState, id string) (string, error) {
	var s resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &s)
	objectType, ok := s.Schema.Type().(types.ObjectType)
	if !ok {
		return "", fmt.Errorf("the schema's type is %T, not an object", s.Schema.Type())
	}
	raw, err := types.ObjectNull(objectType.AttrTypes).ToTerraformValue(ctx)
	if err != nil {
		return "", err
	}
	resp := resource.ImportStateResponse{State: tfsdk.State{Schema: s.Schema, Raw: raw}}
	r.ImportState(ctx, resource.ImportStateRequest{ID: id}, &resp)
	if errs := resp.Diagnostics.Errors(); len(errs) > 0 {
		return errs[0].Summary(), nil
	}
	var imported types.String
	if diags := resp.State.GetAttribute(ctx, path.Root("id"), &imported); diags.HasError() {
		return "", fmt.Errorf("reading the imported id: %v", diags)
	}
	return imported.ValueString(), nil
}

type fakeDatabases struct {
	metapb.DatabaseServiceClient
	items []*metapb.Database
}

func (f fakeDatabases) ListDatabases(context.Context, *metapb.ListDatabasesRequest, ...grpc.CallOption) (*metapb.ListDatabasesResponse, error) {
	return &metapb.ListDatabasesResponse{Items: f.items}, nil
}

type fakeTables struct {
	metapb.TableServiceClient
	items []*metapb.Table
}

func (f fakeTables) ListTables(context.Context, *metapb.ListTablesRequest, ...grpc.CallOption) (*metapb.ListTablesResponse, error) {
	return &metapb.ListTablesResponse{Items: f.items}, nil
}

type fakePipelines struct {
	metapb.IngestPipelineServiceClient
	items []*metapb.IngestPipelineInfo
}

func (f fakePipelines) ListIngestPipelines(context.Context, *metapb.ListIngestPipelinesRequest, ...grpc.CallOption) (*metapb.ListIngestPipelinesResponse, error) {
	return &metapb.ListIngestPipelinesResponse{Pipelines: f.items}, nil
}

type fakeTokens struct {
	metapb.IngestTokenServiceClient
	items []*metapb.IngestTokenInfo
	err   error
}

func (f fakeTokens) ListIngestTokens(context.Context, *metapb.ListIngestTokensRequest, ...grpc.CallOption) (*metapb.ListIngestTokensResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &metapb.ListIngestTokensResponse{Tokens: f.items}, nil
}
