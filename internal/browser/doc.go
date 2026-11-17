// Package browser opens a URL in the operating system's default browser. It is the
// only browser opener of TokenHound and, besides internal/gitx, the only package that
// starts a process (AD-14). It never makes a network request itself.
package browser
