//go:build !unix

package leveldbx

func deferSuspend() {}
func allowSuspend() {}
