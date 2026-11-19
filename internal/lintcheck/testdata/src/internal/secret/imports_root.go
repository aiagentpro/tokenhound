package secret

// VIOLATION depguard secret-is-a-leaf: secret imports nothing from TokenHound.
import tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"

var _ tokenhound.Warning
