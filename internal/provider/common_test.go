package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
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
