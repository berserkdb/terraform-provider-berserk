package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func clientFrom(providerData any, diags *diag.Diagnostics) *client {
	if providerData == nil {
		return nil
	}
	c, ok := providerData.(*client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("Expected *client, got %T. This is a bug in the provider.", providerData))
		return nil
	}
	return c
}

func nameValidators() []validator.String {
	return []validator.String{trimmedValidator{}}
}

func descriptionValidators() []validator.String {
	return []validator.String{trimmedValidator{}, stringvalidator.UTF8LengthAtMost(2000)}
}

type nameChange int

const (
	sameName nameChange = iota
	otherName
	// Only the case of letters outside A to Z differs.
	unclearName
)

// Berserk compares names ignoring case by the locale of its database. Every
// locale folds A to Z alike, but other letters fold differently from one
// locale to another, or not at all.
func compareNames(a, b string) nameChange {
	switch {
	case equalFoldASCII(a, b):
		return sameName
	case strings.EqualFold(a, b) || strings.ToLower(a) == strings.ToLower(b):
		return unclearName
	default:
		return otherName
	}
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if lowerASCII(a[i]) != lowerASCII(b[i]) {
			return false
		}
	}
	return true
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// Berserk cannot rename an object, and deleting one keeps its name taken, so a
// replacement under the same name would delete the object and then fail.
func replaceUnlessCaseOnly(kind string) planmodifier.String {
	const description = "A change other than in the case of A to Z replaces the object."
	return stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
		current := req.StateValue.ValueString()
		if req.PlanValue.IsUnknown() {
			resp.Diagnostics.AddAttributeError(req.Path, "Unknown name", fmt.Sprintf(
				"The new name of %s %q is known only after apply, so the plan cannot tell whether it keeps the %s or replaces it. "+
					"Set a name known when planning, such as by applying what it depends on first with -target.",
				kind, current, kind))
			return
		}
		planned := req.PlanValue.ValueString()
		switch compareNames(current, planned) {
		case sameName:
		case otherName:
			resp.RequiresReplace = true
		case unclearName:
			resp.Diagnostics.AddAttributeError(req.Path, "Change of case outside A to Z", fmt.Sprintf(
				"%q and %q differ in the case of letters outside A to Z. Berserk compares those by the locale of its database, "+
					"so the plan cannot tell whether the change keeps the %s or replaces it. Keep the spelling %q, or choose a name that differs in more than case.",
				current, planned, kind, current))
		}
	}, description, description)
}

// Meta takes a manager of 1 to 256 bytes without control characters.
func managerValidators() []validator.String {
	return []validator.String{
		trimmedValidator{},
		stringvalidator.LengthAtMost(256),
		stringvalidator.RegexMatches(regexp.MustCompile(`^\P{Cc}*$`), "must not contain control characters"),
	}
}

func managerAttribute(kind string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: fmt.Sprintf("The manager Berserk records for the %s: the provider's `managed_by`. "+
			"When Berserk records another manager or none, as after an import or `bzrk %s release`, the plan records it again.",
			kind, strings.ReplaceAll(kind, " ", "-")),
		Computed: true,
	}
}

// planManager plans the provider's manager, so an object that Berserk records
// with another manager or none shows a change that records it again.
func planManager(ctx context.Context, c *client, kind string, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if c == nil || req.Plan.Raw.IsNull() {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("managed_by"), c.manager)...)
	if req.State.Raw.IsNull() {
		return
	}
	var current, name types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("managed_by"), &current)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...)
	if current.IsNull() || current.ValueString() == c.manager {
		return
	}
	resp.Diagnostics.AddWarning(fmt.Sprintf("%s%s %q has another manager", strings.ToUpper(kind[:1]), kind[1:], name.ValueString()),
		fmt.Sprintf("Berserk records %q as its manager. Applying the plan records %q instead. If %q still manages it, each will undo the other's changes.",
			current.ValueString(), c.manager, current.ValueString()))
}

// plannedCreateName is the name a plan creates an object under, when it is
// known. Terraform plans the create of a replacement with no prior state too.
func plannedCreateName(ctx context.Context, c *client, req resource.ModifyPlanRequest, diags *diag.Diagnostics) (string, bool) {
	if c == nil || !req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return "", false
	}
	var name types.String
	diags.Append(req.Plan.GetAttribute(ctx, path.Root("name"), &name)...)
	if name.IsNull() || name.IsUnknown() {
		return "", false
	}
	return name.ValueString(), true
}

// refuseTakenName fails the plan of a create that Berserk would refuse because
// another object holds the name. Applying a replacement under the same name
// would otherwise delete the object before the create fails.
func refuseTakenName[T deletable](diags *diag.Diagnostics, kind, name string, listWithDeleted func() ([]T, error)) {
	items, err := listWithDeleted()
	if err != nil {
		addRPCError(diags, fmt.Sprintf("Checking whether the %s name %q is taken failed", kind, name), err)
		return
	}
	if holder := nameHolder(items, kind, name); holder != "" {
		diags.AddAttributeError(path.Root("name"), fmt.Sprintf("The %s name %q is taken", kind, name), holder)
	}
}

// Berserk refuses any change to a system object, so a plan could never record
// a manager for one.
func refuseSystemImport(diags *diag.Diagnostics, kind, name, dataSource string) {
	detail := fmt.Sprintf("Berserk makes and keeps the system %s %q and refuses any change to it, so this provider cannot manage it.", kind, name)
	if dataSource != "" {
		detail += " Read it with the `" + dataSource + "` data source."
	}
	diags.AddError(fmt.Sprintf("System %s cannot be imported", kind), detail)
}

// Meta trims names and descriptions and clears a blank description, so such a
// value would read back different from the configured one.
type trimmedValidator struct{}

func (trimmedValidator) Description(context.Context) string {
	return "must not be empty or start or end with whitespace"
}

func (v trimmedValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v trimmedValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if s := req.ConfigValue.ValueString(); s == "" || strings.TrimSpace(s) != s {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%q %s.", s, v.Description(ctx)))
	}
}

type notBlankValidator struct{}

func (notBlankValidator) Description(context.Context) string {
	return "must not be blank"
}

func (v notBlankValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v notBlankValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if strings.TrimSpace(req.ConfigValue.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", "The value "+v.Description(ctx)+": leave it unset instead.")
	}
}

func optionalString(v types.String) *string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	s := v.ValueString()
	return &s
}

func stringOrNull(s *string) types.String {
	if s == nil {
		return types.StringNull()
	}
	return types.StringValue(*s)
}

// Names compare ignoring case in meta, so the configured spelling is kept.
func keepName(current types.String, stored string) types.String {
	if !current.IsNull() && !current.IsUnknown() && compareNames(current.ValueString(), stored) == sameName {
		return current
	}
	return types.StringValue(stored)
}
