package repository

import (
	"reflect"
	"strings"

	"gorm.io/gorm"
)

// configurationModels are what an endpoint's run is set up from besides its
// workflow's version, which never changes.
var configurationModels = []any{
	&webhookBindingModel{}, &endpointHandleModel{}, &endpointHostModel{}, &credentialModel{}, &secretBindingModel{}, &variableModel{},
}

// WatchConfiguration calls changed whenever db writes a route, a credential or
// a variable, before the transaction it is written in ends.
func WatchConfiguration(db *gorm.DB, changed func()) error {
	types := make(map[reflect.Type]bool, len(configurationModels))
	tables := make([]string, 0, len(configurationModels))
	for _, model := range configurationModels {
		types[reflect.TypeOf(model).Elem()] = true
		table, err := quotedTable(db, model)
		if err != nil {
			return err
		}
		tables = append(tables, strings.Trim(table, "`\""))
	}
	written := func(tx *gorm.DB) {
		if schema := tx.Statement.Schema; schema != nil && types[schema.ModelType] {
			changed()
		}
	}
	callbacks := db.Callback()
	if err := callbacks.Create().After("gorm:create").Register("kilasflow:configuration", written); err != nil {
		return err
	}
	if err := callbacks.Update().After("gorm:update").Register("kilasflow:configuration", written); err != nil {
		return err
	}
	if err := callbacks.Delete().After("gorm:delete").Register("kilasflow:configuration", written); err != nil {
		return err
	}
	return callbacks.Raw().After("gorm:raw").Register("kilasflow:configuration", func(tx *gorm.DB) {
		statement := tx.Statement.SQL.String()
		for _, table := range tables {
			if strings.Contains(statement, table) {
				changed()
				return
			}
		}
	})
}
