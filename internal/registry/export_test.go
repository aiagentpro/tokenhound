package registry

// UpdateGolden reports whether -update was passed, for the external test package.
func UpdateGolden() bool { return *updateGolden }
