package loadoptions

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/property"
)

// The two loaders a datastore node's pickers are built from.
//
// Named as data rather than as functions, so a node declares which one it
// wants and this package decides what that means. A loader a node could name
// by function would be a function the request could eventually name.
const (
	// DatastoreListLoader answers the data-table resource locator's From
	// list mode with every datastore in the tenant.
	DatastoreListLoader = "datastores"
	// DatastoreMappingColumnsLoader is the schema loader behind the
	// datastore node's resource mapper.
	DatastoreMappingColumnsLoader = "datastores.mappingColumns"
)

// DatastoreDependency is the parameter key the column loader reads: the
// resource locator holding the table the mapper writes into.
const DatastoreDependency = "dataTableId"

// DatastoreOption is one listable datastore.
type DatastoreOption struct {
	ID   string
	Name string
}

// DatastoreColumn is one mappable column of a datastore.
type DatastoreColumn struct {
	Name     string
	Type     string
	ReadOnly bool
	// Options are an options column's allowed values, offered as the
	// mapper's choice list.
	Options []string
}

// mapperOptions renders an options column's allowed values as the mapper's
// choice list: each value is its own label.
func mapperOptions(values []string) []property.PropertyOption {
	if len(values) == 0 {
		return nil
	}
	options := make([]property.PropertyOption, 0, len(values))
	for _, value := range values {
		options = append(options, property.PropertyOption{Label: value, Value: value})
	}
	return options
}

// DatastoreCatalogue is the slice of the row store the data-table loaders
// read: names and columns, never a row.
type DatastoreCatalogue interface {
	ListDatastores(ctx context.Context, tenantID string) ([]datastore.Datastore, error)
	GetDatastore(ctx context.Context, tenantID, id string) (*datastore.Datastore, error)
}

// RegisterDatastores binds both data-table loaders to a row store.
func RegisterDatastores(resolver *Resolver, store DatastoreCatalogue) error {
	if err := resolver.RegisterInternal(DatastoreListLoader, Datastores(
		func(ctx context.Context, tenantID string) ([]DatastoreOption, error) {
			definitions, err := store.ListDatastores(ctx, tenantID)
			if err != nil {
				return nil, err
			}
			listed := make([]DatastoreOption, 0, len(definitions))
			for _, candidate := range definitions {
				listed = append(listed, DatastoreOption{ID: candidate.ID, Name: candidate.Name})
			}
			return listed, nil
		})); err != nil {
		return err
	}
	return resolver.RegisterSchema(DatastoreMappingColumnsLoader, DatastoreColumns(
		func(ctx context.Context, tenantID, ref string, visible func(DatastoreOption) bool) ([]DatastoreColumn, error) {
			definition, err := describedDatastore(ctx, store, tenantID, ref)
			if err != nil {
				return nil, err
			}
			if !visible(DatastoreOption{ID: definition.ID, Name: definition.Name}) {
				return nil, errTableNotVisible
			}
			columns := make([]DatastoreColumn, 0, len(definition.Columns))
			for _, column := range definition.Columns {
				columns = append(columns, DatastoreColumn{
					Name: column.Name, Type: string(column.Type), Options: column.Options,
					// Uploaded, never mapped: the engine refuses a row
					// write that names a file column.
					ReadOnly: column.Type == datastore.ColumnFile,
				})
			}
			return columns, nil
		}))
}

// describedDatastore finds the table a reference names: an id, else a name the
// operator typed, resolved by the one rule a run resolves it by, so the mapper
// never offers the columns of a table a shared name does not pick out.
func describedDatastore(ctx context.Context, store DatastoreCatalogue, tenantID, ref string) (*datastore.Datastore, error) {
	definition, err := store.GetDatastore(ctx, tenantID, ref)
	if err == nil {
		return definition, nil
	}
	if !datastore.IsUnknown(err) {
		return nil, err
	}
	definitions, err := store.ListDatastores(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	id, err := datastore.ResolveByName(definitions, ref)
	if err != nil {
		return nil, err
	}
	for index := range definitions {
		if definitions[index].ID == id {
			return &definitions[index], nil
		}
	}
	return nil, fmt.Errorf("data table %s disappeared while it was read", id)
}

// Datastores answers the data-table locator's list mode from this process's
// own storage, the way Workflows answers the sub-workflow list. The tenancy
// check has to be here: an internal lookup has no egress policy to hide
// behind, so the caller-supplied tenant is the whole boundary.
//
// A caller held to one workflow sees the tables its confinement grants by id,
// and no others: the ones a document it saves may address, so the picker never
// offers a table the save would refuse, and never names one the caller was not
// given. Without a confinement it sees none. A table granted only by name is
// left out, because a picked table is stored by its id and that id is not
// granted; its By-Name locator keeps working.
func Datastores(list func(ctx context.Context, tenantID string) ([]DatastoreOption, error)) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		if list == nil {
			return Result{}, fmt.Errorf("datastore storage is not available on this server")
		}
		if scope.TenantID == "" {
			return Result{}, fmt.Errorf("a datastore list needs a tenant")
		}
		if scope.WorkflowID != "" && scope.Confinement == nil {
			return Result{Options: []Option{}, Reason: noTableGranted}, nil
		}
		found, err := list(ctx, scope.TenantID)
		if err != nil {
			return Result{}, fmt.Errorf("the datastore list could not be read")
		}
		// A name the By-Name locator would refuse as shared is one the picker
		// must not show twice: such a pair survives the unique index where the
		// database folds case less than Go does, and this list is where its
		// owner tells the two apart. Asked of the resolver itself, so the label
		// and the locator can never disagree about which names are the same;
		// quadratic, over one tenant's catalogue, which the datastore limit
		// bounds.
		listed := make([]datastore.Datastore, 0, len(found))
		for _, candidate := range found {
			// Narrowed before the names are compared, so a label never hints
			// at a table this caller may not see.
			if scope.WorkflowID != "" && !scope.Confinement.AllowsDatastoreID(candidate.ID) {
				continue
			}
			listed = append(listed, datastore.Datastore{ID: candidate.ID, Name: candidate.Name})
		}
		if len(listed) == 0 && scope.WorkflowID != "" && !scope.Confinement.TenantDatastores {
			return Result{Options: []Option{}, Reason: noTableGranted}, nil
		}
		options := make([]Option, 0, len(listed))
		for _, candidate := range listed {
			label := candidate.Name
			if _, err := datastore.ResolveByName(listed, candidate.Name); errors.Is(err, datastore.ErrAmbiguousName) {
				label += " · " + shortDatastoreID(candidate.ID)
			}
			options = append(options, Option{Label: label, Value: candidate.ID})
		}
		return Result{Options: options}, nil
	}
}

// noTableGranted is what a caller held to one workflow reads in place of a
// table, or of its columns, that its host did not grant.
const noTableGranted = "this editor was not given access to a data table; the app it is part of decides which ones it can use"

// shortDatastoreID is the tail of a datastore id, which is enough to tell two
// tables apart in a label. The tail rather than the head: an id is a UUIDv7,
// whose leading characters are its creation time, so two tables made the same
// minute share them.
func shortDatastoreID(id string) string {
	const width = 8
	if len(id) <= width {
		return id
	}
	return id[len(id)-width:]
}

// errTableNotVisible is a describe callback's answer about a table its caller
// may not see.
var errTableNotVisible = errors.New("the data table is not visible to this caller")

// DatastoreColumns answers the datastore mapper's column list. The reference
// is whatever the locator resolved to — an id from the list, or a name the
// operator typed — and the describe callback owns that resolution, so this
// layer never learns which mode the picker was in. The callback asks visible
// about the table it found before it reads a column of it.
//
// A caller held to one workflow reads the columns of a table its confinement
// grants and is told nothing about any other: unless every table of the tenant
// is granted, a table that does not exist and one it may not see are one answer.
func DatastoreColumns(describe func(ctx context.Context, tenantID, ref string, visible func(DatastoreOption) bool) ([]DatastoreColumn, error)) SchemaLoader {
	return func(ctx context.Context, scope Scope) (property.MapperSchema, error) {
		if describe == nil {
			return property.MapperSchema{}, fmt.Errorf("datastore storage is not available on this server")
		}
		if scope.TenantID == "" {
			return property.MapperSchema{}, fmt.Errorf("datastore columns need a tenant")
		}
		ref := strings.TrimSpace(scope.Dependencies[DatastoreDependency])
		if ref == "" {
			// Nothing is wrong yet: the person has not got to the table.
			return property.MapperSchema{Fields: []property.MapperField{}, Reason: "choose a data table first"}, nil
		}
		withheld := property.MapperSchema{Fields: []property.MapperField{}, Reason: noTableGranted}
		confined := scope.WorkflowID != ""
		if confined && scope.Confinement == nil {
			return withheld, nil
		}
		columns, err := describe(ctx, scope.TenantID, ref, func(table DatastoreOption) bool {
			return !confined || grantsDatastore(*scope.Confinement, ref, table)
		})
		if errors.Is(err, errTableNotVisible) || (err != nil && confined && !scope.Confinement.TenantDatastores) {
			return withheld, nil
		}
		if err != nil {
			return property.MapperSchema{}, fmt.Errorf("the data table's columns could not be read")
		}
		fields := make([]property.MapperField, 0, len(columns))
		for _, column := range columns {
			fields = append(fields, property.MapperField{
				ID: column.Name, DisplayName: column.Name,
				Type: datastoreMapperType(column.Type), ReadOnly: column.ReadOnly,
				CanBeUsedToMatch: true, Options: mapperOptions(column.Options),
			})
		}
		return property.MapperSchema{Fields: fields}, nil
	}
}

// grantsDatastore reports whether a confinement grants the table a reference
// was resolved to.
//
// The resolved table is what is asked about, not the reference: a grant made by
// id also carries the name the table had at mint, and a table renamed since
// leaves that name free for another one. Only a grant that never had an id, from
// a By-Name locator in the owner's own document, is a grant of whatever table
// holds the name; the reference has to be that name too, so that a name spelled
// like an id is not read as one.
func grantsDatastore(confinement embed.Confinement, ref string, table DatastoreOption) bool {
	if confinement.AllowsDatastoreID(table.ID) {
		return true
	}
	if ref == table.ID {
		return false
	}
	byName := make([]datastore.Datastore, 0, len(confinement.Datastores))
	for _, granted := range confinement.Datastores {
		if granted.ID == "" {
			byName = append(byName, datastore.Datastore{Name: granted.Name})
		}
	}
	_, err := datastore.ResolveByName(byName, table.Name)
	return err == nil || errors.Is(err, datastore.ErrAmbiguousName)
}

// mapperType renders a datastore wire type in the mapper's own vocabulary.
// The catalogue stores date under that name while the mapper calls it
// dateTime; anything unrecognised degrades to a string rather than refusing
// a column the table legitimately holds.
func datastoreMapperType(wire string) string {
	switch strings.ToLower(strings.TrimSpace(wire)) {
	case "number", "integer", "reference":
		return "number"
	case "boolean":
		return "boolean"
	case "date", "datetime":
		return "dateTime"
	case "options":
		return "options"
	case "json":
		return "object"
	default:
		// string, and decimal and dateOnly: a decimal is typed as text so
		// its digits survive the form exactly, and a calendar day as text so
		// no time zone moves it.
		return "string"
	}
}
