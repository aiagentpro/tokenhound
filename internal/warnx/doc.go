// Package warnx builds report warnings from errors as {code, location, detail_code}, so
// foreign error text never reaches warnings, logs or MCP output. It is the only package
// allowed to read error text.
package warnx
