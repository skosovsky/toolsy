package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type files map[string][]byte

func (set files) hashes() map[string]string {
	sums := make(map[string]string, len(set))
	for name, b := range set {
		sums[name] = digest(b)
	}
	return sums
}
func cleanDir(path string) bool {
	info, err := os.Lstat(path) // #nosec G703 -- host paths only, reject symlinks.
	return filepath.IsAbs(path) && filepath.Clean(path) == path && err == nil && info.IsDir()
}
func regular(path string) bool {
	info, err := os.Lstat(path) // #nosec G703 -- host paths only, reject symlinks.
	return err == nil && info.Mode().IsRegular()
}
func sameLock(inode os.FileInfo, dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, lockName)) // #nosec G703 -- fixed lock filename.
	return err == nil && os.SameFile(inode, info)
}
func read(path string) ([]byte, error) {
	if !filepath.IsAbs(path) || !regular(path) {
		return nil, errors.New("regular file required")
	}
	f, err := os.Open(path) // #nosec G304 G703 -- trusted local file checked above.
	if err != nil {
		return nil, err
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if err = errors.Join(e, f.Close()); err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, errors.New("input limit exceeded")
	}
	return b, nil
}
func readSource(dir string) (files, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	set := make(files)
	total := 0
	for _, entry := range entries {
		name := entry.Name()
		if name != journal && !strings.HasSuffix(name, ".checkpoint.json") {
			continue
		}
		if !utf8.ValidString(name) || len(set) >= 1024 {
			return nil, errors.New("invalid inventory")
		}
		b, e := read(filepath.Join(dir, name))
		if e != nil {
			return nil, e
		}
		total += len(b)
		if total > 8*limit {
			return nil, errors.New("inventory limit exceeded")
		}
		set[name] = b
	}
	if set[journal] == nil {
		return nil, errors.New("missing journal")
	}
	return set, nil
}
func (m migration) write(path string, data []byte) error {
	f, err := os.OpenFile(
		path,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		0600,
	) // #nosec G304 G703 -- exclusive creation in private destination.
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, m.syncFile(f), f.Close()); err != nil {
		return err
	}
	actual, e := read(path)
	if e != nil || !bytes.Equal(actual, data) {
		return errors.New("copy verification failed")
	}
	return nil
}
func (m migration) flush(dir string) error {
	f, err := os.Open(dir) // #nosec G304 G703 -- trusted output directory.
	if err != nil {
		return err
	}
	return errors.Join(m.syncFile(f), f.Close())
}
func (m migration) copySet(dir string, set files) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for name, b := range set {
		if err := m.write(filepath.Join(dir, name), b); err != nil {
			return err
		}
	}
	return m.flush(dir)
}
func (m migration) publish(src, dst files, r *report) error {
	archive := filepath.Join(m.target, "archive")
	stage := filepath.Join(m.target, "stage")
	current := filepath.Join(m.target, "current")
	if err := os.Mkdir(m.target, 0700); err != nil {
		return err
	}
	if err := m.copySet(archive, src); err != nil {
		return err
	}
	if err := m.saveEvidence(archive, r); err != nil {
		return err
	}
	if err := m.copySet(stage, dst); err != nil {
		return err
	}
	if err := os.Link(filepath.Join(m.source, lockName), filepath.Join(stage, lockName)); err != nil {
		return err
	}
	if err := m.flush(stage); err != nil {
		return err
	}
	if err := os.Rename(stage, current); err != nil {
		return err
	} // #nosec G703 -- private new destination.
	if err := m.flush(m.target); err != nil {
		return err
	}
	if err := m.flush(filepath.Dir(m.target)); err != nil {
		return err
	}
	history, err := readSource(archive)
	if err != nil || !maps.EqualFunc(src, history, bytes.Equal) {
		return errors.New("archive mismatch")
	}
	if err = m.validate(history[journal]); err != nil {
		return err
	}
	active, err := readSource(current)
	if err != nil || !maps.EqualFunc(dst, active, bytes.Equal) {
		return errors.New("output mismatch")
	}
	return active.verifyCurrent()
}
func (m migration) saveEvidence(dir string, r *report) error {
	b, err := read(m.planFile)
	if err != nil || digest(b) != r.PlanSHA {
		return errors.New("plan changed")
	}
	if err = m.write(filepath.Join(dir, "plan.json"), b); err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err = m.write(filepath.Join(dir, "report.json"), raw); err != nil {
		return err
	}
	return m.flush(dir)
}

func siblings(source, target string) bool {
	a, err := os.Lstat(filepath.Dir(source))
	if err != nil || !a.IsDir() {
		return false
	}
	b, err := os.Lstat(filepath.Dir(target))
	return err == nil && os.SameFile(a, b) && source != filepath.Dir(source)
}
