package compiler

import (
	"fmt"
	"strings"

	"github.com/plystra/data/declaration"
)

func validateNamespaceIdentifier(namespace string) error {
	if strings.HasPrefix(namespace, "pg_") {
		return fmt.Errorf("%w: namespace %q uses PostgreSQL's reserved pg_ prefix", ErrSchemaCompilation, namespace)
	}
	return nil
}

func validateIdentifier(name string) error {
	if len(name) > 63 {
		return fmt.Errorf("identifier %q exceeds PostgreSQL's 63-byte limit", name)
	}
	return nil
}

func validateColumnIdentifier(name string) error {
	if err := validateIdentifier(name); err != nil {
		return err
	}
	// PostgreSQL reserves these names for implicit system columns, even quoted.
	switch name {
	case "tableoid", "xmin", "cmin", "xmax", "cmax", "ctid":
		return fmt.Errorf("column %q conflicts with a PostgreSQL system column", name)
	}
	return nil
}

func validateTableIdentifiers(table declaration.Table) error {
	names := []string{table.ID}
	for _, column := range table.Columns {
		if err := validateColumnIdentifier(column.ID); err != nil {
			return fmt.Errorf("%w: table %s: %v", ErrSchemaCompilation, table.ID, err)
		}
	}
	for _, constraint := range table.Constraints {
		names = append(names, constraint.ID)
	}
	for _, index := range table.Indexes {
		names = append(names, index.ID)
	}
	for _, name := range names {
		if err := validateIdentifier(name); err != nil {
			return fmt.Errorf("%w: table %s: %v", ErrSchemaCompilation, table.ID, err)
		}
	}
	return nil
}

// Tables, explicit indexes, and constraint-backed indexes share PostgreSQL's
// schema relation namespace. CHECK and FK names remain table-local.
type relationNames map[string]string

func (names relationNames) add(namespace, name, owner string) error {
	key := namespace + "." + name
	if previous, exists := names[key]; exists {
		return fmt.Errorf("%w: relation %s is used by %s and %s", ErrSchemaCompilation, key, previous, owner)
	}
	names[key] = owner
	return nil
}

func (names relationNames) addTable(member SchemaMember, table declaration.Table) error {
	if err := names.add(member.Model.Namespace, table.ID, "table "+table.ID); err != nil {
		return err
	}
	for _, constraint := range table.Constraints {
		if constraint.Kind == declaration.ConstraintPrimaryKey || constraint.Kind == declaration.ConstraintUnique {
			if err := names.add(member.Model.Namespace, constraint.ID, "constraint "+table.ID+"."+constraint.ID); err != nil {
				return err
			}
		}
	}
	for _, index := range table.Indexes {
		if err := names.add(member.Model.Namespace, index.ID, "index "+table.ID+"."+index.ID); err != nil {
			return err
		}
	}
	return nil
}
