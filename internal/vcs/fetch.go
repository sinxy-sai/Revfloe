package vcs

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
)

type advertisement struct {
	scratch      string
	local        *repo
	peer         *wireSession
	head         string
	refs, peeled map[string]string
}

func (r *repo) advertiseRemote(name string, push bool) (*advertisement, error) {
	loc, err := r.remoteLocation(name, push)
	if err != nil {
		return nil, err
	}
	e, err := remoteEndpoint(loc)
	if err != nil {
		return nil, err
	}
	a := &advertisement{peeled: map[string]string{}}
	if e.scheme == "" {
		if !push && isBundleFile(loc) {
			return r.loadBundle(loc, "fetch", io.Discard)
		}
		a.local, err = openRepo(loc, false)
		if err != nil {
			return nil, err
		}
		if a.local.hashName() != r.hashName() {
			return nil, errors.New("object formats differ")
		}
		a.refs, a.head, err = a.local.publicRefs(!push)
		if err != nil {
			return nil, err
		}
		for ref, id := range a.refs {
			if !push && strings.HasPrefix(ref, tagsPrefix) {
				a.peeled[ref], err = a.local.peeledTag(id)
				if err != nil {
					return nil, err
				}
			}
		}
	} else {
		service := uploadService
		if push {
			service = receiveService
		}
		if !push && r.bootstrap != nil {
			a.peer, r.bootstrap = r.bootstrap, nil
		} else {
			a.peer, err = r.connect(e, service)
		}
		if err != nil {
			return nil, err
		}
		if a.peer.algorithm() != r.hashName() {
			a.close()
			return nil, errors.New("object formats differ")
		}
		a.refs, a.head, a.peeled = a.peer.refs, a.peer.head, a.peer.peeled
	}
	return a, nil
}
func (a *advertisement) close() {
	if a.scratch != "" {
		os.RemoveAll(a.scratch)
		a.scratch = ""
	}
	if a.peer != nil {
		a.peer.abort()
	}
}
func (a *advertisement) finish() error {
	if a.peer != nil {
		return a.peer.finish()
	}
	return nil
}

type fetchPlan struct {
	updates  map[string]refspec
	sources  map[string]string
	removed  map[string]string
	autoTags map[string]string
	first    string
}

func (p *fetchPlan) add(s refspec, id string) error {
	if p.first == "" {
		p.first = s.src
	}
	p.sources[s.src] = id
	if s.dst == "" {
		return nil
	}
	if s.dst == "HEAD" || validRef(s.dst) != nil || unsafeText(s.dst) || strings.HasPrefix(s.dst, remotesPrefix) && strings.HasSuffix(s.dst, "/HEAD") {
		return fmt.Errorf("unsafe fetch destination %s", s.dst)
	}
	if old, ok := p.updates[s.dst]; ok {
		if old.src != s.src {
			return fmt.Errorf("multiple remote refs map to %s", s.dst)
		}
		s.force = s.force || old.force
	}
	p.updates[s.dst] = s
	return nil
}

func (r *repo) planFetch(name string, raw []string, opt options, a *advertisement, local map[string]string) (*fetchPlan, error) {
	configured, err := r.fetchSpecs(name)
	if err != nil {
		return nil, err
	}
	explicit := len(raw) > 0
	if opt.has("--refmap") {
		if !explicit {
			return nil, errors.New("--refmap requires explicit fetch refspecs")
		}
		configured = nil
		if opt["--refmap"] != "" {
			configured, err = parseSpecs(strings.Split(opt["--refmap"], "\n"), false, nil)
			if err != nil {
				return nil, err
			}
		}
	}
	specs := configured
	if explicit {
		specs, err = parseSpecs(raw, false, a.refs)
		if err != nil {
			return nil, err
		}
	}
	prune := r.boolean(remoteSection(name), "prune", r.boolean("fetch", "prune", false))
	prune = (prune || opt.has("--prune") || opt.has("-p") || opt.has("prune-only")) && !opt.has("--no-prune")
	pruneTags := (opt.has("--prune-tags") || opt.has("-P") || r.boolean(remoteSection(name), "prunetags", r.boolean("fetch", "prunetags", false))) && !opt.has("--no-prune-tags")
	tags := opt.has("--tags") || opt.has("-t") || !opt.has("--no-tags") && r.config(remoteSection(name), "tagopt") == "--tags"
	pruneSpecs := specs
	if tags || prune && pruneTags {
		specs = append(specs, refspec{src: tagsPrefix + "*", dst: tagsPrefix + "*"})
	}
	if prune && pruneTags {
		pruneSpecs = specs
	}
	p := &fetchPlan{updates: map[string]refspec{}, sources: map[string]string{}, removed: map[string]string{}, autoTags: map[string]string{}}
	var positive bool
	ordered := keys(a.refs)
	for _, s := range specs {
		if s.negative {
			continue
		}
		positive = true
		if opt.has("prune-only") {
			continue
		}
		candidates := ordered
		if !strings.Contains(s.src, "*") {
			if a.refs[s.src] == "" && !validOID(s.src) {
				if !explicit && prune || (s.src == "HEAD" || opt.has("clone")) && len(a.refs) == 0 {
					continue
				}
				return nil, fmt.Errorf("no such remote ref: %s", s.src)
			}
			candidates = []string{s.src}
		}
		for _, src := range candidates {
			dst, match := mapPattern(src, s.src, s.dst)
			if !match || specs.excludes(src) {
				continue
			}
			id := a.refs[src]
			if validOID(src) {
				for _, oid := range a.refs {
					if oid == src {
						id = oid
						break
					}
				}
				if id == "" {
					return nil, errors.New("requested object is not advertised")
				}
			}
			if err = p.add(refspec{src: src, dst: dst, force: s.force}, id); err != nil {
				return nil, err
			}
			if explicit {
				for _, extra := range configured.mappings(src) {
					if extra.dst != dst {
						if err = p.add(extra, id); err != nil {
							return nil, err
						}
					}
				}
			}
		}
	}
	if !positive {
		return nil, errors.New("expected a positive fetch refspec")
	}
	if prune {
		for dest, id := range local {
			if _, live := p.updates[dest]; live || !pruneSpecs.stale(dest, a.refs) {
				continue
			}
			symbolic, err := r.symbolicTarget(dest)
			if err != nil {
				return nil, err
			}
			if symbolic != "" {
				continue
			}
			p.removed[dest] = id
		}
	}
	if opt.has("prune-only") {
		return p, nil
	}
	// Implicit tags may follow the selected history. They never expand
	// the requested history, overwrite a local tag or participate in prune.
	if !tags && !opt.has("--no-tags") && r.config(remoteSection(name), "tagopt") != "--no-tags" {
		tips := map[string]bool{}
		for _, id := range p.sources {
			tips[id] = true
		}
		for _, ref := range ordered {
			if !strings.HasPrefix(ref, tagsPrefix) || specs.excludes(ref) || local[ref] != "" || p.sources[ref] != "" {
				continue
			}
			id := a.refs[ref]
			if tips[id] || tips[a.peeled[ref]] {
				if err := p.add(refspec{src: ref, dst: ref}, id); err != nil {
					return nil, err
				}
			} else {
				p.autoTags[ref] = id
			}
		}
	}
	if !explicit && p.sources[a.head] != "" {
		p.first = a.head
	}
	return p, nil
}

func (r *repo) validateFetch(p *fetchPlan, old map[string]string, opt options) error {
	active, _, err := r.head()
	if err != nil {
		return err
	}
	if p.removed[active] != "" {
		return errors.New("cannot prune the current branch")
	}
	for dst, s := range p.updates {
		id := p.sources[s.src]
		if dst == active && !r.bare {
			return errors.New("cannot fetch into the checked-out branch")
		}
		if strings.HasPrefix(dst, headsPrefix) {
			if _, err := r.getCommit(id); err != nil {
				return err
			}
		}
		if old[dst] == "" || old[dst] == id || s.force || opt.has("--force") || opt.has("-f") {
			continue
		}
		if strings.HasPrefix(dst, tagsPrefix) {
			return fmt.Errorf("would overwrite tag %s", dst)
		}
		if strings.HasPrefix(dst, headsPrefix) {
			if ok, err := r.fastForward(old[dst], id); err != nil || !ok {
				return fmt.Errorf("non-fast-forward fetch of %s", dst)
			}
		}
	}
	return nil
}

func (r *repo) fetch(name string, raw []string, opt options, w io.Writer) (string, error) {
	d, err := r.depthOptions(opt)
	if err != nil {
		return "", err
	}
	if r.promisor == name {
		d.filter = r.filter
	}
	if opt.has("--filter") {
		if opt.has("--no-filter") || !validRemoteName(name) {
			return "", errors.New("filter requires a named remote")
		}
		d.filter = opt["--filter"]
		if _, err = blobLimit(d.filter); err != nil {
			return "", err
		}
	}
	if opt.has("--no-filter") {
		d.filter = ""
	}
	d.fresh = opt.has("--refetch") || opt.has("--no-filter")
	if (opt.has("--tags") || opt.has("-t")) && opt.has("--no-tags") || opt.has("--no-prune") && (opt.has("-p") || opt.has("--prune")) {
		return "", errors.New("conflicting fetch options")
	}
	a, err := r.advertiseRemote(name, false)
	if err != nil {
		return "", err
	}
	defer a.close()
	head := strings.TrimPrefix(a.head, headsPrefix)
	if opt.has("clone") {
		choice := opt.get("-b", opt["--branch"])
		if choice == "" {
			choice = head
			if len(a.refs) > 0 && a.refs[headsPrefix+choice] == "" {
				choice = ""
				if a.refs[headsPrefix+"main"] != "" {
					choice = "main"
				}
			}
		}
		if choice == "" && len(a.refs) > 0 {
			for _, ref := range keys(a.refs) {
				if strings.HasPrefix(ref, headsPrefix) {
					choice = strings.TrimPrefix(ref, headsPrefix)
					break
				}
			}
		}
		if choice == "" || choice == "HEAD" {
			choice = "master"
		}
		head = choice
		if _, err = branchRef(choice); err != nil {
			return "", err
		}
		single := opt.has("--single-branch") || d.requested() && !opt.has("--no-single-branch")
		if len(a.refs) > 0 && a.refs[headsPrefix+choice] == "" {
			if a.refs[tagsPrefix+choice] == "" {
				return "", fmt.Errorf("no such remote branch or tag: %s", choice)
			}
			tag := tagsPrefix + choice
			opt["clone-tag"] = tag
			mappings := []string{tag + ":" + tag}
			if !single {
				mappings = append(mappings, "+"+headsPrefix+"*:"+trackingPrefix(name)+"*")
			}
			if err = r.changeSetting(remoteSection(name), "fetch", mappings, false); err != nil {
				return "", err
			}
		} else if single {
			if err = r.setBranches(name, []string{choice}, false); err != nil {
				return "", err
			}
		}
	}
	local, err := r.refs()
	if err != nil {
		return "", err
	}
	config, err := os.ReadFile(r.file("config"))
	if err != nil {
		return "", err
	}
	plan, err := r.planFetch(name, raw, opt, a, local)
	if err != nil {
		return "", err
	}
	dry := opt.has("-n") || opt.has("--dry-run")
	var report strings.Builder
	for _, ref := range keys(plan.removed) {
		fmt.Fprintf(&report, "[pruned] %s\n", strings.TrimPrefix(ref, remotesPrefix))
	}
	if opt.has("prune-only") || dry || len(plan.sources) == 0 {
		if err = a.finish(); err != nil {
			return "", err
		}
		if len(plan.removed) > 0 && !dry {
			if err = r.mutate("remote prune", func() error {
				if e := r.expect("config", config); e != nil {
					return e
				}
				return r.deleteRefs(plan.removed)
			}); err != nil {
				return "", err
			}
		}
		if dry {
			plan.report(&report, local)
		}
		fmt.Fprint(w, report.String())
		return head, nil
	}
	err = r.mutate("fetch", func() error {
		if e := r.expect("config", config); e != nil {
			return e
		}
		if opt.has("--filter") {
			if r.promisor != "" && r.promisor != name {
				return errors.New("multiple promisor remotes not supported")
			}
			if err := r.changeSetting(remoteSection(name), "promisor", []string{"true"}, false); err != nil {
				return err
			}
			if err := r.changeSetting(remoteSection(name), "partialclonefilter", []string{d.filter}, false); err != nil {
				return err
			}
			r.filter = d.filter
			r.promisor = name
		} else if opt.has("--no-filter") && r.promisor == name {
			if err := r.changeSetting(remoteSection(name), "partialclonefilter", nil, false); err != nil {
				return err
			}
			r.filter = ""
		}
		r.receiving = d.filter != ""
		defer func() { r.receiving = false }()
		tips := map[string]bool{}
		for _, id := range plan.sources {
			tips[id] = true
		}
		wants := map[string]bool{}
		for id := range tips {
			found, e := r.hasObject(id)
			if e != nil {
				return e
			}
			if !found || d.requested() || d.fresh {
				wants[id] = true
			}
		}
		b := boundary{}
		maps.Copy(b, r.shallow)
		if len(wants) == 0 {
			if err := a.finish(); err != nil {
				return err
			}
		} else if a.local != nil {
			b, err = a.local.shallowTransfer(r, keys(wants), d)
			if err != nil {
				return err
			}
		} else {
			if err = a.peer.fetch(r, keys(wants), d, b, len(plan.autoTags) > 0); err != nil {
				return err
			}
			for id := range a.peer.shallow {
				if has, e := r.hasObject(id); e != nil {
					return e
				} else if has {
					b[id] = true
				}
			}
		}
		view := *r
		view.shallow = b
		var graph []string
		// Existing tips need no second full verification on a no-op fetch.
		// If tags may follow, traverse the graph without opening every blob.
		if len(wants) > 0 {
			graph, err = view.reachable(keys(tips), nil)
		} else if len(plan.autoTags) > 0 {
			graph, err = view.walkObjects(keys(tips), nil, nil, false)
		}
		if err != nil {
			return err
		}
		reachable := map[string]bool{}
		for _, id := range graph {
			reachable[id] = true
		}
		for id := range b {
			if !r.shallow[id] && !reachable[id] {
				return errors.New("unrelated shallow boundary in response")
			}
			if !r.shallow[id] && !d.requested() && !opt.has("clone") && !opt.has("--update-shallow") {
				return errors.New("shallow source requires --update-shallow")
			}
		}
		for id := range r.shallow {
			if !b[id] && !reachable[id] {
				return errors.New("unrelated unshallow response")
			}
		}
		if err = r.saveShallow(b); err != nil {
			return err
		}
		for ref, id := range plan.autoTags {
			target := id
			if peeled := a.peeled[ref]; peeled != "" {
				target = peeled
			}
			if !reachable[target] {
				continue
			}
			if id != target && a.local != nil {
				if err = transfer(a.local, r, []string{id}); err != nil {
					return err
				}
			}
			has, e := r.hasObject(id)
			if e != nil {
				return e
			}
			if !has {
				continue
			}
			if id != target {
				if _, err = view.reachable([]string{id}, nil); err != nil {
					return err
				}
			}
			if err = plan.add(refspec{src: ref, dst: ref}, id); err != nil {
				return err
			}
		}
		if err = view.validateFetch(plan, local, opt); err != nil {
			return err
		}
		if err = r.deleteRefs(plan.removed); err != nil {
			return err
		}
		for _, ref := range keys(plan.updates) {
			id := plan.sources[plan.updates[ref].src]
			if local[ref] != id {
				if err := r.update(ref, local[ref], id, "fetch "+name+": "+ref); err != nil {
					return err
				}
			}
		}
		if opt.has("clone") && a.head != "" && a.head != "HEAD" {
			if target, e := r.trackingRef(name, a.head); e == nil && plan.updates[target].src != "" {
				if err = r.setRemoteHead(name, target); err != nil {
					return err
				}
			}
		}
		plan.report(&report, local)
		if opt.has("--no-write-fetch-head") {
			return nil
		}
		var lines strings.Builder
		if opt.has("--append") || opt.has("-a") {
			c, e := r.watch("FETCH_HEAD", false)
			if e != nil {
				return e
			}
			lines.Write(c.Before.data)
		}
		fmt.Fprintf(&lines, "%s\t\t%s\n", plan.sources[plan.first], plan.first)
		for _, src := range keys(plan.sources) {
			if src != plan.first {
				fmt.Fprintf(&lines, "%s\tnot-for-merge\t%s\n", plan.sources[src], src)
			}
		}
		return r.setMeta("FETCH_HEAD", []byte(lines.String()))
	})
	if err != nil {
		return "", err
	}
	fmt.Fprint(w, report.String())
	return head, r.loadShallow()
}

func (p *fetchPlan) report(w io.Writer, local map[string]string) {
	for _, ref := range keys(p.updates) {
		id := p.sources[p.updates[ref].src]
		if local[ref] != id {
			fmt.Fprintf(w, "%s -> %s\n", id[:7], strings.TrimPrefix(ref, remotesPrefix))
		}
	}
}
