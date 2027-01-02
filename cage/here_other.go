//go:build !darwin

package cage

func here() System { return System{Err: ErrNone} }
