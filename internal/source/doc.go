// Package source is the first pipeline stage: adapters read files, staged changes, git
// history, images, notebooks, agent surfaces, stdin and forge orgs, and emit content
// chunks with their Location. Sources never detect keys themselves.
package source
