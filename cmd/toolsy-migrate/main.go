// Command toolsy-migrate performs a single, stopped-world filejournal cutover.
package main

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/skosovsky/toolsy"
)

type migration struct {
	source, target, planFile string
	apply                    bool
	validate                 func([]byte) error
	syncFile                 func(*os.File) error
}

func main() {
	var m migration
	var reader string
	flag.StringVar(&m.source, "source", "", "absolute frozen directory containing operations.json and checkpoints")
	flag.StringVar(&m.target, "target", "", "absolute absent destination directory")
	flag.StringVar(&m.planFile, "plan", "", "absolute host-verified plan")
	flag.StringVar(&reader, "reader", "", "absolute trusted v0.20.9 reader executable")
	flag.BoolVar(&m.apply, "apply", false, "write a verified copy")
	flag.Parse()
	m.validate = func(raw []byte) error { return readOld(reader, raw) }
	m.syncFile = (*os.File).Sync
	var r report
	if flag.NArg() != 0 || m.run(&r) != nil {
		fmt.Fprintln(
			os.Stderr,
			"migration refused or incomplete, keep writers stopped and verify sources, evidence and storage",
		)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		os.Exit(1)
	}
}

func readOld(reader string, raw []byte) error {
	info, err := buildinfo.ReadFile(reader)
	if err != nil {
		return err
	}
	for _, d := range info.Deps {
		if d.Path != "github.com/skosovsky/toolsy" || d.Version != "v0.20.9" || d.Replace != nil ||
			d.Sum != "h1:UBG3NUm/JGuDI+6wcvAzkPGDNriGy7DM3TAjAPmXeCU=" {
			continue
		}
		if !filepath.IsAbs(reader) {
			break
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(
			ctx,
			reader,
		) // #nosec G204 G702 -- explicitly supplied trusted offline reader, no journal arguments.
		cmd.Stdin = bytes.NewReader(raw)
		out, e := cmd.Output()
		if e != nil || string(out) != digest(raw) {
			break
		}
		return nil
	}
	return errors.New("legacy validation failed")
}

func (m migration) run(r *report) (err error) {
	if !cleanDir(m.source) || m.apply != (m.target != "") ||
		(m.apply && (!filepath.IsAbs(m.target) || filepath.Clean(m.target) != m.target || !siblings(m.source, m.target) || m.planFile == "")) {
		return errors.New("invalid migration paths")
	}
	path := filepath.Join(m.source, lockName)
	if !regular(path) {
		return errors.New("existing lock required")
	}
	f, err := os.Open(path) // #nosec G304 G703 -- trusted regular lock in stopped host directory.
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err = lock(f); err != nil {
		return err
	}
	inode, err := f.Stat()
	if err != nil {
		return err
	}
	src, err := readSource(m.source)
	if err != nil {
		return err
	}
	if err = m.validate(src[journal]); err != nil {
		return err
	}
	dst, err := m.prepare(src, r)
	if err != nil {
		return err
	}
	if m.apply {
		if err = m.publish(src, dst, r); err != nil {
			return err
		}
		if !sameLock(inode, filepath.Join(m.target, "current")) {
			return errors.New("output lock changed")
		}
	}
	check, err := readSource(m.source)
	if err != nil || !sameLock(inode, m.source) || !maps.EqualFunc(src, check, bytes.Equal) {
		return errors.New("source changed")
	}
	return nil
}

func (m migration) prepare(src files, r *report) (files, error) {
	r.Files = src.hashes()
	r.Sizes = make(map[string]int)
	next, err := inspectHistory(src[journal], r)
	if err != nil {
		return nil, err
	}
	p, err := m.checkPlan(src, r)
	if err != nil {
		return nil, err
	}
	dst := make(files)
	for name, b := range src {
		r.Sizes[name] = len(b)
		if name == journal {
			continue
		}
		var current *authority
		if m.planFile != "" {
			a := p.Sessions[name]
			current = &a
		}
		dst[name], err = convertCheckpoint(b, current)
		if err != nil {
			return nil, err
		}
	}
	if m.planFile == "" {
		return dst, nil
	}
	dst[journal], err = json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if err = dst.verifyCurrent(); err != nil {
		return nil, err
	}
	r.Output = dst.hashes()
	return dst, nil
}

func (set files) verifyCurrent() error {
	var snapshot toolsy.OperationSnapshot
	if err := strict(set[journal], &snapshot); err != nil {
		return err
	}
	if _, err := toolsy.RestoreOperationStore(snapshot); err != nil {
		return err
	}
	for name, b := range set {
		if len(b) > limit {
			return errors.New("oversized output")
		}
		if name != journal {
			var cp toolsy.SessionCheckpoint
			if err := strict(b, &cp); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m migration) checkPlan(src files, r *report) (plan, error) {
	var p plan
	if m.planFile == "" {
		return p, nil
	}
	raw, e := read(m.planFile)
	if e != nil {
		return p, e
	}
	if e = strict(raw, &p); e != nil {
		return p, e
	}
	encoded, err := json.Marshal(p)
	if err != nil || !sameShape(raw, encoded) {
		return p, errors.New("incomplete host plan")
	}
	if p.Proofs == nil || p.Sessions == nil || !maps.Equal(r.Files, p.Files) || len(p.Sessions) != len(src)-1 {
		return p, errors.New("plan differs from source")
	}
	if e = r.verifyProofs(src[journal], p); e != nil {
		return p, e
	}
	r.PlanSHA = digest(raw)
	return p, nil
}
