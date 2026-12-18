package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/berserkdb/terraform-provider-berserk/internal/metapb"
)

var (
	_ resource.Resource                = &tableResource{}
	_ resource.ResourceWithConfigure   = &tableResource{}
	_ resource.ResourceWithImportState = &tableResource{}
	_ resource.ResourceWithModifyPlan  = &tableResource{}
)

type tableResource struct {
	client *client
}

type tableModel struct {
	ID          types.String `tfsdk:"id"`
	DatabaseID  types.String `tfsdk:"database_id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Retention   types.String `tfsdk:"retention"`
	ManagedBy   types.String `tfsdk:"managed_by"`
}

func newTableResource() resource.Resource {
	return &tableResource{}
}

func (r *tableResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_table"
}

func (r *tableResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A table in a database.\n\n" +
			"Destroying a table deletes it with a restore window, as `bzrk table delete` does without `--immediate`. " +
			"A table that a view or an ingest pipeline uses is refused. The name stays taken in its database until Berserk purges the table, at least 7 days later: " +
			"a plan that creates a table of the same name there fails, including one that replaces the table under its own name, such as with `-replace`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The table's id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"database_id": schema.StringAttribute{
				MarkdownDescription: "The id of the table's database. Changing it replaces the table.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The table's name: letters, digits and `_`, unique in its database ignoring case. Changing the case of A to Z keeps the table. A table cannot be renamed, so any other change replaces it, and a change in the case of other letters is refused. A new name must be known when planning.",
				Required:            true,
				Validators:          nameValidators(),
				PlanModifiers:       []planmodifier.String{replaceUnlessCaseOnly("table")},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Free text shown with the table, at most 2000 characters.",
				Optional:            true,
				Validators:          descriptionValidators(),
			},
			"retention": schema.StringAttribute{
				MarkdownDescription: "How long the table keeps its data, such as `30d`, `12h` or `7d 12h` (units `s`, `m`, `h`, `d`, `w`). Unset, no retention is configured.",
				Optional:            true,
				Validators:          []validator.String{retentionValidator{}},
			},
			"managed_by": managerAttribute("table"),
		},
	}
}

func (r *tableResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *tableResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planManager(ctx, r.client, "table", req, resp)
	name, ok := plannedCreateName(ctx, r.client, req, &resp.Diagnostics)
	if !ok {
		return
	}
	var databaseID types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("database_id"), &databaseID)...)
	if databaseID.IsNull() || databaseID.IsUnknown() {
		return
	}
	refuseTakenName(&resp.Diagnostics, "table", name, func() ([]*metapb.Table, error) {
		return r.client.listTables(ctx, databaseID.ValueString(), true)
	})
}

func (r *tableResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan tableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	databaseID, name := plan.DatabaseID.ValueString(), plan.Name.ValueString()
	plan.ManagedBy = types.StringValue(r.client.manager)
	created, err := r.client.tables.CreateTable(ctx, &metapb.CreateTableRequest{
		DatabaseId: databaseID,
		Name:       name,
		ManagedBy:  optionalString(plan.ManagedBy),
	})
	if err != nil {
		hint := nameTakenHint(err, "table", name, func() ([]*metapb.Table, error) {
			return r.client.listTables(ctx, databaseID, true)
		})
		resp.Diagnostics.AddError(fmt.Sprintf("Creating table %q failed", name), describeRPCError(err)+hint)
		return
	}
	plan.ID = types.StringValue(created.GetId())

	saved := plan
	saved.Description, saved.Retention = types.StringNull(), types.StringNull()
	if !plan.Description.IsNull() {
		if err := r.setDescription(ctx, plan); err != nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Setting the description of table %q failed", name), err)
			return
		}
		saved.Description = plan.Description
	}
	if !plan.Retention.IsNull() {
		if err := r.setRetention(ctx, plan); err != nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
			resp.Diagnostics.AddError(fmt.Sprintf("Setting the retention of table %q failed", name), describeRPCError(err))
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *tableResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state tableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	table, err := r.client.tables.GetTable(ctx, &metapb.GetTableRequest{
		DatabaseId: state.DatabaseID.ValueString(),
		TableId:    state.ID.ValueString(),
	})
	if isNotFound(err) || (err == nil && table.GetTombstone() != nil) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addRPCError(&resp.Diagnostics, "Reading table failed", err)
		return
	}
	state.Name = keepName(state.Name, table.GetName())
	state.Description = stringOrNull(table.Description)
	state.Retention = readRetention(state.Retention, table.RetentionNs)
	state.ManagedBy = stringOrNull(table.ManagedBy)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *tableResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state tableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	if !plan.Description.Equal(state.Description) {
		if err := r.setDescription(ctx, plan); err != nil {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Setting the description of table %q failed", name), err)
			return
		}
	}
	if !sameRetention(plan.Retention, state.Retention) {
		if err := r.setRetention(ctx, plan); err != nil {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Setting the retention of table %q failed", name), err)
			return
		}
	}
	plan.ManagedBy = types.StringValue(r.client.manager)
	if !plan.ManagedBy.Equal(state.ManagedBy) {
		_, err := r.client.tables.SetTableManager(ctx, &metapb.SetTableManagerRequest{
			DatabaseId: plan.DatabaseID.ValueString(),
			TableId:    plan.ID.ValueString(),
			ManagedBy:  optionalString(plan.ManagedBy),
		})
		if err != nil {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Recording the manager of table %q failed", name), err)
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *tableResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state tableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	deleted, err := r.client.tables.DeleteTable(ctx, &metapb.DeleteTableRequest{
		DatabaseId: state.DatabaseID.ValueString(),
		TableId:    state.ID.ValueString(),
	})
	if err != nil {
		if !isNotFound(err) {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Deleting table %q failed", name), err)
		}
		return
	}
	if blocked := deleted.GetBlocked(); blocked != nil {
		var users []string
		for _, v := range blocked.GetViews() {
			users = append(users, fmt.Sprintf("view %q", v.GetName()))
		}
		for _, p := range blocked.GetIngestPipelines() {
			users = append(users, fmt.Sprintf("ingest pipeline %q", p.GetName()))
		}
		resp.Diagnostics.AddError(fmt.Sprintf("Deleting table %q was refused", name),
			"The table is in use by "+strings.Join(users, ", ")+". Remove it from them first.")
	}
}

func (r *tableResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	database, table, ok := strings.Cut(req.ID, "/")
	if !ok || database == "" || table == "" {
		resp.Diagnostics.AddError("Invalid import id", fmt.Sprintf("Expected <database>/<table>, each a name or an id, got %q.", req.ID))
		return
	}
	databases, err := r.client.listDatabases(ctx, false)
	if err != nil {
		addRPCError(&resp.Diagnostics, "Listing databases failed", err)
		return
	}
	db, ok := findByIDOrName(databases, database)
	if !ok {
		resp.Diagnostics.AddError("Database not found", fmt.Sprintf("No database has the name or id %q.", database))
		return
	}
	tables, err := r.client.listTables(ctx, db.GetId(), false)
	if err != nil {
		addRPCError(&resp.Diagnostics, "Listing tables failed", err)
		return
	}
	t, ok := findByIDOrName(tables, table)
	if !ok {
		resp.Diagnostics.AddError("Table not found", fmt.Sprintf("No table in database %q has the name or id %q.", db.GetName(), table))
		return
	}
	if t.GetSystem() {
		refuseSystemImport(&resp.Diagnostics, "table", t.GetName(), "berserk_table")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), t.GetId())...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("database_id"), db.GetId())...)
}

func (r *tableResource) setDescription(ctx context.Context, plan tableModel) error {
	_, err := r.client.tables.SetTableDescription(ctx, &metapb.SetTableDescriptionRequest{
		DatabaseId:  plan.DatabaseID.ValueString(),
		TableId:     plan.ID.ValueString(),
		Description: optionalString(plan.Description),
	})
	return err
}

func (r *tableResource) setRetention(ctx context.Context, plan tableModel) error {
	req := &metapb.SetTableRetentionRequest{
		DatabaseId: plan.DatabaseID.ValueString(),
		TableId:    plan.ID.ValueString(),
	}
	if !plan.Retention.IsNull() {
		d, err := parseRetention(plan.Retention.ValueString())
		if err != nil {
			return err
		}
		ns := d.Nanoseconds()
		req.RetentionNs = &ns
	}
	_, err := r.client.tables.SetTableRetention(ctx, req)
	return err
}

func sameRetention(a, b types.String) bool {
	if a.IsNull() || b.IsNull() {
		return a.IsNull() && b.IsNull()
	}
	da, errA := parseRetention(a.ValueString())
	db, errB := parseRetention(b.ValueString())
	return errA == nil && errB == nil && da == db
}

// readRetention keeps the configured spelling of a retention meta stores the same.
func readRetention(current types.String, storedNs *int64) types.String {
	if storedNs == nil {
		return types.StringNull()
	}
	stored := time.Duration(*storedNs)
	if !current.IsNull() && !current.IsUnknown() {
		if d, err := parseRetention(current.ValueString()); err == nil && d == stored {
			return current
		}
	}
	return types.StringValue(formatRetention(stored))
}

type retentionValidator struct{}

func (retentionValidator) Description(_ context.Context) string {
	return "must be a duration such as 30d, 12h or 7d 12h"
}

func (v retentionValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (retentionValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := parseRetention(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid retention", err.Error())
	}
}
