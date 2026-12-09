//go:build !windows

package java

import "errors"

type unsupportedRegistry struct{}

func defaultRegistry() Registry { return unsupportedRegistry{} }

func (unsupportedRegistry) Subkeys(RegRoot, string, RegView) ([]string, error) {
	return nil, errors.ErrUnsupported
}

func (unsupportedRegistry) StringValue(RegRoot, string, string, RegView) (string, error) {
	return "", errors.ErrUnsupported
}
