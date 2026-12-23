//go:build !unix

package admin

func restrictUmask() func() {
	return func() {}
}
