package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/berserkdb/terraform-provider-berserk/internal/metapb"
)

var (
	_ resource.Resource                = &databaseResource{}
	_ resource.ResourceWithConfigure   = &databaseResource{}
	_ resource.ResourceWithImportState = &databaseResource{}
	_ resource.ResourceWithModifyPlan  = &databaseResource{}
)

type databaseResource struct {
	client *client
}

type databaseModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	ManagedBy   types.String `tfsdk:"managed_by"`
}

func newDatabaseResource() resource.Resource {
	return &databaseResource{}
}

func (r *databaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database"
}

func (r *databaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A database: a namespace for tables, views and functions.\n\n" +
			"Destroying a database deletes it with a restore window, as `bzrk database delete` does without `--immediate`. " +
			"A database that still has tables, views, lookup tables or functions is refused, and so is one whose tables an ingest pipeline routes to. " +
			"The name stays taken until Berserk purges the database, at least 7 days later: " +
			"a plan that creates a database of the same name fails, including one that replaces the database under its own name, such as with `-replace`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The database's id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The database's name: letters, digits and `_`, unique in the cluster ignoring case. Changing the case of A to Z keeps the database. A database cannot be renamed, so any other change replaces it, and a change in the case of other letters is refused. A new name must be known when planning.",
				Required:            true,
				Validators:          nameValidators(),
				PlanModifiers:       []planmodifier.String{replaceUnlessCaseOnly("database")},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Free text shown with the database, at most 2000 characters.",
				Optional:            true,
				Validators:          descriptionValidators(),
			},
			"managed_by": managerAttribute("database"),
		},
	}
}

func (r *databaseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *databaseResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planManager(ctx, r.client, "database", req, resp)
	if name, ok := plannedCreateName(ctx, r.client, req, &resp.Diagnostics); ok {
		refuseTakenName(&resp.Diagnostics, "database", name, func() ([]*metapb.Database, error) {
			return r.client.listDatabases(ctx, true)
		})
	}
}

func (r *databaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan databaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()
	plan.ManagedBy = types.StringValue(r.client.manager)
	created, err := r.client.databases.CreateDatabase(ctx, &metapb.CreateDatabaseRequest{
		Name:      name,
		ManagedBy: optionalString(plan.ManagedBy),
	})
	if err != nil {
		hint := nameTakenHint(err, "database", name, func() ([]*metapb.Database, error) {
			return r.client.listDatabases(ctx, true)
		})
		resp.Diagnostics.AddError(fmt.Sprintf("Creating database %q failed", name), describeRPCError(err)+hint)
		return
	}
	plan.ID = types.StringValue(created.GetDatabase().GetId())

	if !plan.Description.IsNull() {
		_, err := r.client.databases.SetDatabaseDescription(ctx, &metapb.SetDatabaseDescriptionRequest{
			DatabaseId:  plan.ID.ValueString(),
			Description: optionalString(plan.Description),
		})
		if err != nil {
			plan.Description = types.StringNull()
			resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Setting the description of database %q failed", name), err)
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *databaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state databaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := r.client.listDatabases(ctx, false)
	if err != nil {
		addRPCError(&resp.Diagnostics, "Reading database failed", err)
		return
	}
	db, ok := findByID(items, state.ID.ValueString())
	if !ok {
		resp.State.RemoveResource(ctx)
		return
	}
	state.Name = keepName(state.Name, db.GetName())
	state.Description = stringOrNull(db.Description)
	state.ManagedBy = stringOrNull(db.ManagedBy)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *databaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state databaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Description.Equal(state.Description) {
		_, err := r.client.databases.SetDatabaseDescription(ctx, &metapb.SetDatabaseDescriptionRequest{
			DatabaseId:  state.ID.ValueString(),
			Description: optionalString(plan.Description),
		})
		if err != nil {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Setting the description of database %q failed", state.Name.ValueString()), err)
			return
		}
	}
	plan.ManagedBy = types.StringValue(r.client.manager)
	if !plan.ManagedBy.Equal(state.ManagedBy) {
		_, err := r.client.databases.SetDatabaseManager(ctx, &metapb.SetDatabaseManagerRequest{
			DatabaseId: state.ID.ValueString(),
			ManagedBy:  optionalString(plan.ManagedBy),
		})
		if err != nil {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Recording the manager of database %q failed", state.Name.ValueString()), err)
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *databaseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state databaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.databases.DeleteDatabase(ctx, &metapb.DeleteDatabaseRequest{DatabaseId: state.ID.ValueString()})
	if err != nil && !isNotFound(err) {
		addRPCError(&resp.Diagnostics, fmt.Sprintf("Deleting database %q failed", state.Name.ValueString()), err)
	}
}

func (r *databaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	items, err := r.client.listDatabases(ctx, false)
	if err != nil {
		addRPCError(&resp.Diagnostics, "Listing databases failed", err)
		return
	}
	db, ok := findByIDOrName(items, req.ID)
	if !ok {
		resp.Diagnostics.AddError("Database not found", fmt.Sprintf("No database has the name or id %q.", req.ID))
		return
	}
	if db.GetSystem() {
		refuseSystemImport(&resp.Diagnostics, "database", db.GetName(), "berserk_database")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), db.GetId())...)
}
