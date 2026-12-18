package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/berserkdb/terraform-provider-berserk/internal/metapb"
)

func TestManagerValidators(t *testing.T) {
	cases := []struct {
		value string
		ok    bool
	}{
		{"terraform", true},
		{"terraform:github.com/acme/infra", true},
		{strings.Repeat("a", 256), true},
		{strings.Repeat("é", 128), true},
		{strings.Repeat("a", 257), false},
		{strings.Repeat("é", 129), false},
		{"", false},
		{" terraform", false},
		{"terraform\n", false},
		{"terra\tform", false},
		{"terra\u0085form", false},
	}
	for _, c := range cases {
		req := validator.StringRequest{Path: path.Root("managed_by"), ConfigValue: types.StringValue(c.value)}
		var resp validator.StringResponse
		for _, v := range managerValidators() {
			v.ValidateString(context.Background(), req, &resp)
		}
		if accepted := !resp.Diagnostics.HasError(); accepted != c.ok {
			t.Errorf("managed_by %q: accepted = %v, want %v: %v", c.value, accepted, c.ok, resp.Diagnostics)
		}
	}
}

func TestNameChange(t *testing.T) {
	ctx := context.Background()
	object, err := types.ObjectValueMust(map[string]attr.Type{}, map[string]attr.Value{}).ToTerraformValue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		current string
		planned types.String
		replace bool
		refused string
	}{
		{"tf_e2e", types.StringValue("TF_E2E"), false, ""},
		{"café", types.StringValue("Café"), false, ""},
		{"tf_e2e", types.StringValue("tf_e2e2"), true, ""},
		{"café", types.StringValue("cafe"), true, ""},
		{"straße", types.StringValue("STRASSE"), true, ""},
		{"café", types.StringValue("CAFÉ"), false, "Change of case outside A to Z"},
		{"İstanbul", types.StringValue("istanbul"), false, "Change of case outside A to Z"},
		{"ſ", types.StringValue("s"), false, "Change of case outside A to Z"},
		{"tf_e2e", types.StringUnknown(), false, "Unknown name"},
	}
	for _, c := range cases {
		req := planmodifier.StringRequest{
			Path:       path.Root("name"),
			State:      tfsdk.State{Raw: object},
			Plan:       tfsdk.Plan{Raw: object},
			StateValue: types.StringValue(c.current),
			PlanValue:  c.planned,
		}
		var resp planmodifier.StringResponse
		replaceUnlessCaseOnly("database").PlanModifyString(ctx, req, &resp)
		refused := ""
		if errs := resp.Diagnostics.Errors(); len(errs) > 0 {
			refused = errs[0].Summary()
		}
		if resp.RequiresReplace != c.replace || refused != c.refused {
			t.Errorf("%q -> %s: replace = %v, refused %q; want %v, %q", c.current, c.planned, resp.RequiresReplace, refused, c.replace, c.refused)
		}
	}
}

func TestRefuseTakenName(t *testing.T) {
	ctx := context.Background()
	deleted := &metapb.Tombstone{DeleteAtUnixNs: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC).UnixNano()}
	c := &client{
		databases: fakeDatabases{items: []*metapb.Database{{Id: "d1", Name: "app"}, {Id: "d2", Name: "old", Tombstone: deleted}}},
		tables:    fakeTables{items: []*metapb.Table{{Id: "t1", Name: "logs"}, {Id: "t2", Name: "old", Tombstone: deleted}}},
		pipelines: fakePipelines{items: []*metapb.IngestPipelineInfo{{Id: "p1", Name: "app"}}},
		tokens:    fakeTokens{items: []*metapb.IngestTokenInfo{{Id: "k1", Name: "app"}, {Id: "k2", Name: "old", Tombstone: deleted}, {Id: "k3", Name: "CAFÉ"}}},
	}
	unreachable := &client{tokens: fakeTokens{err: status.Error(codes.Unavailable, "connection refused")}}
	named := func(name types.String) map[string]attr.Value { return map[string]attr.Value{"name": name} }
	inDatabase := func(databaseID types.String) map[string]attr.Value {
		return map[string]attr.Value{"name": types.StringValue("LOGS"), "database_id": databaseID}
	}
	cases := []struct {
		resource resource.ResourceWithModifyPlan
		values   map[string]attr.Value
		update   bool
		refused  string
	}{
		{&ingestTokenResource{client: c}, named(types.StringValue("APP")), false, `The ingest token name "APP" is taken`},
		{&ingestTokenResource{client: c}, named(types.StringValue("old")), false, `The ingest token name "old" is taken`},
		{&ingestTokenResource{client: c}, named(types.StringValue("café")), false, `The ingest token name "café" is taken`},
		{&ingestTokenResource{client: c}, named(types.StringValue("new")), false, ""},
		{&ingestTokenResource{client: c}, named(types.StringUnknown()), false, ""},
		{&ingestTokenResource{client: c}, named(types.StringValue("app")), true, ""},
		{&ingestTokenResource{}, named(types.StringValue("app")), false, ""},
		{&ingestTokenResource{client: unreachable}, named(types.StringValue("new")), false, `Checking whether the ingest token name "new" is taken failed`},
		{&databaseResource{client: c}, named(types.StringValue("old")), false, `The database name "old" is taken`},
		{&ingestPipelineResource{client: c}, named(types.StringValue("App")), false, `The ingest pipeline name "App" is taken`},
		{&tableResource{client: c}, inDatabase(types.StringValue("d1")), false, `The table name "LOGS" is taken`},
		{&tableResource{client: c}, inDatabase(types.StringUnknown()), false, ""},
	}
	for _, tc := range cases {
		refused, err := modifyPlan(ctx, tc.resource, tc.values, tc.update)
		if err != nil {
			t.Fatalf("planning %T %v: %v", tc.resource, tc.values, err)
		}
		if refused != tc.refused {
			t.Errorf("planning %T %v (update %v): refused %q, want %q", tc.resource, tc.values, tc.update, refused, tc.refused)
		}
	}
}

// modifyPlan runs r's ModifyPlan on a plan that sets values, with no prior
// state unless update, and returns the summary of its first error.
func modifyPlan(ctx context.Context, r resource.ResourceWithModifyPlan, values map[string]attr.Value, update bool) (string, error) {
	var s resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &s)
	objectType, ok := s.Schema.Type().(types.ObjectType)
	if !ok {
		return "", fmt.Errorf("the schema's type is %T, not an object", s.Schema.Type())
	}
	null, err := types.ObjectNull(objectType.AttrTypes).ToTerraformValue(ctx)
	if err != nil {
		return "", err
	}
	plan := tfsdk.Plan{Schema: s.Schema, Raw: null}
	for name, value := range values {
		if diags := plan.SetAttribute(ctx, path.Root(name), value); diags.HasError() {
			return "", fmt.Errorf("setting %s: %v", name, diags)
		}
	}
	state := tfsdk.State{Schema: s.Schema, Raw: null}
	if update {
		state.Raw = plan.Raw
	}
	resp := resource.ModifyPlanResponse{Plan: plan}
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{Config: tfsdk.Config{Schema: s.Schema, Raw: plan.Raw}, Plan: plan, State: state}, &resp)
	if errs := resp.Diagnostics.Errors(); len(errs) > 0 {
		return errs[0].Summary(), nil
	}
	return "", nil
}
