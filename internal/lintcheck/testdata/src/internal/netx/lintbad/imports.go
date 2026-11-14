// Package lintbad is a fixture inside netx that imports a non-model package.
package lintbad

// VIOLATION depguard netx-gitx-imports-model-and-secret.
import _ "github.com/aiagentpro/tokenhound/internal/warnx"
