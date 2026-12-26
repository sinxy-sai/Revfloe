package vcs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

func (r *repo) storageCommand(cmd string, opt options, args []string, in io.Reader, out io.Writer, invalid error) error {
	verbose := opt.has("-v") || opt.has("--verbose")
	if cmd == "verify-pack" {
		return r.verifyPacks(args, verbose, out)
	}
	if len(args) > 0 {
		return invalid
	}
	switch cmd {
	case "count-objects":
		return r.countObjects(verbose || opt.has("-vH"), opt.has("-H") || opt.has("--human-readable") || opt.has("-vH"), out)
	case "gc", "repack", "prune":
		for _, flag := range []string{"-ad", "-da", "-Ad", "-dA"} {
			if opt.has(flag) {
				opt["-a"] = ""
				opt["-d"] = ""
			}
		}
		return r.maintenance(cmd, opt, out)
	case "index-pack":
		if !opt.has("--stdin") {
			return invalid
		}
		guard, err := r.guard()
		if err != nil {
			return err
		}
		defer guard.Close()
		if err = r.finishPrevious(); err != nil {
			return err
		}
		name, err := r.readPack(in)
		if err != nil {
			return err
		}
		if name != "" {
			fmt.Fprintln(out, "pack\t"+strings.TrimPrefix(name, "pack-"))
		}
		return nil
	case "pack-objects":
		if !opt.has("--stdout") || opt.has("--all") && opt.has("--revs") {
			return invalid
		}
		settings, err := packSettings(opt)
		if err != nil {
			return err
		}
		settings.ofs = opt.has("--delta-base-offset")
		ids, err := r.packSelection(opt, in)
		if err != nil {
			return err
		}
		_, err = r.writePack(out, ids, settings, nil)
		return err
	}
	return invalid
}

func (r *repo) packSelection(opt options, src io.Reader) ([]string, error) {
	var ids []string
	if opt.has("--all") {
		refs, err := r.refs()
		if err != nil {
			return nil, err
		}
		_, head, err := r.head()
		if err != nil {
			return nil, err
		}
		for _, name := range keys(refs) {
			ids = append(ids, refs[name])
		}
		if head != "" {
			ids = append(ids, head)
		}
		return r.sendObjects(ids, nil)
	}
	scan := bufio.NewScanner(src)
	seen := map[string]bool{}
	exclude := map[string]bool{}
	for scan.Scan() {
		fields := strings.Fields(scan.Text())
		if len(fields) == 0 {
			continue
		}
		item := fields[0]
		if opt.has("--revs") {
			rev, negative := strings.CutPrefix(item, "^")
			id, err := r.resolve(rev)
			if err != nil {
				return nil, err
			}
			if negative {
				exclude[id] = true
				continue
			}
			item = id
		}
		if !validOID(item) {
			return nil, errors.New("pack-objects expects full object IDs or --revs")
		}
		item = strings.ToLower(item)
		if !seen[item] {
			ids = append(ids, item)
			seen[item] = true
		}
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if opt.has("--revs") {
		return r.sendObjects(ids, exclude)
	}
	return ids, nil
}
