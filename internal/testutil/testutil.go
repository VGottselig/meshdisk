// Package testutil: shared helpers for tests (building nodes, test key).
package testutil

import (
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/model"
)

// TestKey: fixed recovery key for tests.
const TestKey = "AAAA-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"

// Now: fixed time for placement tests.
var Now = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

// G: Gruppenstandard.
var G = config.GroupDefaults()

// FID: folder ID of a test node.
func FID(name, slug string) string { return config.FolderID(name, slug, TestKey) }

type spec struct {
	offered float64
	size    float64
	copies  int
	folders []string
	age     int
	edit    []func(*model.Node)
}

// Opt modifies a test node.
type Opt func(*spec)

func Offered(gb float64) Opt { return func(s *spec) { s.offered = gb } }
func Size(gb float64) Opt    { return func(s *spec) { s.size = gb } }
func Copies(c int) Opt       { return func(s *spec) { s.copies = c } }
func Age(sec int) Opt        { return func(s *spec) { s.age = sec } }
func Folders(f ...string) Opt {
	return func(s *spec) { s.folders = append([]string{}, f...) }
}
func Irregular() Opt { return Edit(func(n *model.Node) { n.Availability = config.Irregular }) }

// Account: the device belongs to the account of key (signed like a real device).
func Account(key string) Opt {
	return Edit(func(n *model.Node) {
		n.Account, n.AccountKey = config.AccountID(key), config.AccountPublicKey(key)
		n.AccountSig = config.AccountSign(key, n.ID)
	})
}

// Edit: any change to the finished node.
func Edit(f func(*model.Node)) Opt { return func(s *spec) { s.edit = append(s.edit, f) } }

// Node: ID "ID-<NAME>", 100 GB offered, folder "docs" with 10 GB and 2 copies.
func Node(name string, opts ...Opt) (string, model.Node) {
	sp := spec{offered: 100, size: 10, copies: 2, folders: []string{"docs"}}
	for _, o := range opts {
		o(&sp)
	}
	id := "ID-" + strings.ToUpper(name)
	n := model.Node{ID: id, Name: name, OfferedGB: sp.offered,
		Heartbeat: model.ISO(Now.Add(-time.Duration(sp.age) * time.Second)),
		Repos:     map[string]model.Repo{}, Holding: map[string]model.Holding{}}
	for _, f := range sp.folders {
		n.Repos[FID(name, f)] = model.Repo{Label: f, Slug: f, SizeGB: sp.size, Copies: sp.copies,
			Replicas: map[string]model.Replica{}}
	}
	for _, e := range sp.edit {
		e(&n)
	}
	return id, n
}

// Nodes builds a group from nodes.
func Nodes(list ...model.Node) model.Nodes {
	out := model.Nodes{}
	for _, n := range list {
		out[n.ID] = n
	}
	return out
}

// N: node without returning the ID (for Nodes(...)).
func N(name string, opts ...Opt) model.Node {
	_, n := Node(name, opts...)
	return n
}
