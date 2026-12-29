//go:build !darwin

package netcard

import (
	"context"
	"errors"
	"net/netip"
	"os"

	"bridgedeck/gateway/internal/client"
)

var errMac = errors.New("only on the Mac")

type Card struct {
	Name string
	File *os.File
}

func Serve(string) error                                                  { return errMac }
func Open(context.Context, string, netip.Addr, netip.Addr) (*Card, error) { return nil, errMac }
func (*Card) Set(client.Routes) (bool, error)                             { return true, errMac }
func (*Card) Close()                                                      {}
func LocalNets(string) []netip.Prefix                                     { return nil }
func Infrastructure() []netip.Addr                                        { return nil }
