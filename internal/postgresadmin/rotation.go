package postgresadmin

func rotationEligible(row CatalogRow, protected bool) bool {
	return row.Owner != "" && !protected && row.OwnerCanLogin && row.Managed()
}
