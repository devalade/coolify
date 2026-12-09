package policies

// ResourceTables lists the tables that hold the resources of an environment,
// in the order AccessResolver::RESOURCE_MODELS lists their models.
func ResourceTables() []ResourceTable {
	return []ResourceTable{
		{Table: "applications", Additional: true},
		{Table: "services"},
		{Table: "standalone_postgresqls"},
		{Table: "standalone_mysqls"},
		{Table: "standalone_mariadbs"},
		{Table: "standalone_mongodbs"},
		{Table: "standalone_redis"},
		{Table: "standalone_keydbs"},
		{Table: "standalone_dragonflies"},
		{Table: "standalone_clickhouses"},
		{Table: "standalone_sqlites"},
	}
}
