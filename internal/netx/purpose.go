package netx

// Purpose tags every client with why it talks to the network. The set is closed:
// New refuses any other value with code purpose.
type Purpose string

// The closed purpose enum (AD-7).
const (
	// PurposeVerify: a read-only call to the provider that issued a key.
	PurposeVerify Purpose = "verify"
	// PurposeRegistry: fetching a registry snapshot.
	PurposeRegistry Purpose = "registry"
	// PurposeForge: calls to a code forge (GitHub, GitLab) for org scans and fixes.
	PurposeForge Purpose = "forge"
	// PurposeAlert: alert reporters (webhooks, chat).
	PurposeAlert Purpose = "alert"
	// PurposeImage: pulling container image layers.
	PurposeImage Purpose = "image"
	// PurposeGit: network access handed to git.
	PurposeGit Purpose = "git"
	// PurposePing: the opt-in usage ping.
	PurposePing Purpose = "ping"
)

// Purposes returns every valid purpose in a fixed order.
func Purposes() []Purpose {
	return []Purpose{PurposeVerify, PurposeRegistry, PurposeForge, PurposeAlert, PurposeImage, PurposeGit, PurposePing}
}

// Valid reports whether p is one of Purposes.
func (p Purpose) Valid() bool {
	for _, q := range Purposes() {
		if p == q {
			return true
		}
	}
	return false
}
