package sqldb

// DevDatabase is the database name in development and tests. The server
// names its database after the app the same way, with dashes as underscores.
const DevDatabase = "keelson"

// Roles are the three login roles of one app database.
type Roles struct {
	Owner  string
	App    string
	Backup string
}

// RolesOf returns the roles that the server's database script creates for
// database db, so development, tests and production use one naming.
func RolesOf(db string) Roles {
	return Roles{Owner: db + "_owner", App: db + "_app", Backup: db + "_backup"}
}

// DevURL is the development URL of role in DevDatabase. Its password is the
// role name, which production refuses.
func DevURL(role string) string {
	return "postgres://" + role + ":" + role + "@127.0.0.1:5432/" + DevDatabase + "?sslmode=disable"
}
