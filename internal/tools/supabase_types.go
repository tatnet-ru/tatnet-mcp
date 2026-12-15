package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type typesInput struct {
	DatabaseID string   `json:"database_id"`
	Schemas    []string `json:"schemas,omitempty" jsonschema:"Exact schema names, default public. Maximum 1000 columns across all schemas."`
}
type typesOutput struct {
	Types string `json:"types"`
}

// Keep one column per row. Aggregated JSON can exceed the API's 4096-byte cell cap.
const typesSQL = `SELECT n.nspname,c.relname,c.relkind,a.attname,
CASE WHEN base.typnamespace='pg_catalog'::regnamespace THEN base.typname ELSE '' END,
t.typcategory='A', NOT a.attnotnull, a.atthasdef OR a.attidentity<>'',
a.attgenerated<>'' OR a.attidentity='a'
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid
JOIN pg_catalog.pg_type t ON t.oid=a.atttypid
JOIN pg_catalog.pg_type base ON base.oid=CASE WHEN t.typcategory='A' THEN t.typelem ELSE t.oid END
WHERE n.nspname IN ($schemas) AND c.relkind IN ('r','p','v','m')
AND a.attnum>0 AND NOT a.attisdropped
ORDER BY n.nspname,c.relkind IN ('v','m'),c.relname,a.attnum`

func (t *Tools) generateTypes(ctx context.Context, _ *mcp.CallToolRequest, in typesInput) (*mcp.CallToolResult, typesOutput, error) {
	_, out, err := t.scopedCatalog(ctx, SchemaFilter{CatalogPage: CatalogPage{DatabaseID: in.DatabaseID, Limit: 1000}, Schemas: in.Schemas}, typesSQL)
	if err != nil {
		return nil, typesOutput{}, err
	}
	if !out.OK || len(out.Results) != 1 {
		return nil, typesOutput{}, fmt.Errorf("could not read schema for type generation")
	}
	stmt := out.Results[0]
	if stmt.Truncated {
		return nil, typesOutput{}, fmt.Errorf("catalog truncated, request fewer schemas")
	}
	types, err := renderTypes(stmt.Rows)
	return nil, typesOutput{Types: types}, err
}

func tsName(name string) string {
	data, _ := json.Marshal(name)
	return string(data)
}

func tsType(name string) string {
	switch name {
	case "int2", "int4", "int8", "float4", "float8", "numeric", "oid":
		return "number"
	case "bool":
		return "boolean"
	case "json", "jsonb":
		return "Json"
	case "uuid", "text", "varchar", "bpchar", "name", "bytea", "date", "timestamp", "timestamptz", "time", "timetz", "interval", "inet", "cidr", "macaddr", "xml":
		return "string"
	default:
		return "unknown"
	}
}

type tsRelation struct {
	name                string
	view                bool
	row, insert, update []string
}

func renderTypes(rows [][]*string) (string, error) {
	var schemas []string
	relations := map[string][]*tsRelation{}
	for _, row := range rows {
		if len(row) != 9 {
			return "", fmt.Errorf("invalid schema result")
		}
		for _, v := range row {
			if v == nil {
				return "", fmt.Errorf("missing column metadata")
			}
		}
		schema, name, kind, col := *row[0], *row[1], *row[2], tsName(*row[3])
		list := relations[schema]
		if len(list) == 0 {
			schemas = append(schemas, schema)
		}
		if len(list) == 0 || list[len(list)-1].name != name {
			list = append(list, &tsRelation{name: name, view: kind == "v" || kind == "m"})
			relations[schema] = list
		}
		rel := list[len(list)-1]
		typ := tsType(*row[4])
		if *row[5] == "t" {
			typ += "[]"
		}
		nullable := *row[6] == "t"
		if nullable {
			typ += " | null"
		}
		rel.row = append(rel.row, col+": "+typ)
		optional := ""
		if nullable || *row[7] == "t" {
			optional = "?"
		}
		if *row[8] == "t" {
			typ = "never"
			optional = "?"
		}
		rel.insert = append(rel.insert, col+optional+": "+typ)
		rel.update = append(rel.update, col+"?: "+typ)
	}
	var b strings.Builder
	b.WriteString("export type Json = string | number | boolean | null | Json[] | { [key: string]: Json | undefined }\nexport type Database = {\n")
	for _, schema := range schemas {
		fmt.Fprintf(&b, "  %s: {\n", tsName(schema))
		for _, group := range []string{"Tables", "Views"} {
			fmt.Fprintf(&b, "    %s: {\n", group)
			for _, rel := range relations[schema] {
				if rel.view != (group == "Views") {
					continue
				}
				fmt.Fprintf(&b, "      %s: {\n        Row: { %s }\n", tsName(rel.name), strings.Join(rel.row, "; "))
				if !rel.view {
					fmt.Fprintf(&b, "        Insert: { %s }\n        Update: { %s }\n", strings.Join(rel.insert, "; "), strings.Join(rel.update, "; "))
				}
				b.WriteString("        Relationships: []\n      }\n")
			}
			b.WriteString("    }\n")
		}
		b.WriteString("    Functions: {}\n    Enums: {}\n    CompositeTypes: {}\n  }\n")
	}
	b.WriteString("}\n")
	return b.String(), nil
}
