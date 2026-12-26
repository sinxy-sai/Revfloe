package vcs

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type refUpdate struct {
	src, ref, old, tip string
	force              bool
}

func pushDestination(ref string) bool {
	return ref != "HEAD" && validRef(ref) == nil && !unsafeText(ref) &&
		!(strings.HasPrefix(ref, remotesPrefix) && strings.HasSuffix(ref, "/HEAD")) &&
		!strings.HasPrefix(ref, "refs/bisect/") && !strings.HasPrefix(ref, "refs/worktree/") && !strings.HasPrefix(ref, "refs/rewritten/")
}

// A lease is an additional precondition, even for an otherwise valid
// fast-forward. The receive command also carries the advertised old ID.
func (r *repo) checkLease(name string, u refUpdate, lease string) (bool, error) {
	branch, expected, explicit := strings.Cut(lease, ":")
	if branch != "" {
		ref, err := qualify(branch, nil)
		if err != nil || !pushDestination(ref) {
			return false, errors.New("invalid lease ref")
		}
		if ref != u.ref {
			return false, nil
		}
	}
	if explicit {
		if expected != "" && !validOID(expected) {
			id, err := r.resolve(expected)
			if err != nil {
				return false, err
			}
			expected = id
		}
	} else {
		ref, err := r.trackingRef(name, u.ref)
		if err != nil {
			return false, err
		}
		if !strings.HasPrefix(ref, remotesPrefix) {
			return false, errors.New("lease requires a remote-tracking ref")
		}
		expected, err = r.ref(ref)
		if err != nil {
			return false, err
		}
	}
	if expected != u.old {
		return false, fmt.Errorf("stale lease for %s", u.ref)
	}
	return true, nil
}

func (r *repo) planPush(name, active string, raw []string, opt options, a *advertisement) ([]refUpdate, error) {
	local, err := r.refs()
	if err != nil {
		return nil, err
	}
	if opt.has("--mirror") {
		if len(raw) > 0 || opt.has("--all") || opt.has("--tags") || opt.has("-u") || opt.has("--set-upstream") || opt.has("--delete") || opt.has("-d") || opt.has("--force-with-lease") {
			return nil, errors.New("incompatible mirror push options")
		}
		var updates []refUpdate
		for _, ref := range keys(local) {
			if pushDestination(ref) {
				updates = append(updates, refUpdate{ref, ref, a.refs[ref], local[ref], true})
			}
		}
		for _, ref := range keys(a.refs) {
			if local[ref] == "" && pushDestination(ref) {
				updates = append(updates, refUpdate{"", ref, a.refs[ref], "", true})
			}
		}
		return updates, nil
	}
	all, tags := opt.has("--all") || opt.has("--branches"), opt.has("--tags")
	del := opt.has("--delete") || opt.has("-d")
	if del && (all || tags || len(raw) == 0) || all && (tags || len(raw) > 0) {
		return nil, errors.New("incompatible push arguments")
	}
	if del {
		for i, dst := range raw {
			if strings.ContainsAny(dst, ":*^+") {
				return nil, errors.New("expected a remote ref to delete")
			}
			dst, err = qualify(dst, a.refs)
			if err != nil {
				return nil, err
			}
			raw[i] = ":" + dst
		}
	}
	if all {
		raw = append(raw, headsPrefix+"*:"+headsPrefix+"*")
	}
	if tags {
		raw = append(raw, tagsPrefix+"*:"+tagsPrefix+"*")
	}
	if len(raw) == 0 {
		raw, err = r.remoteValues(name, "push")
		if err != nil {
			return nil, err
		}
		if len(raw) == 0 {
			if active == "HEAD" {
				return nil, errors.New("specify HEAD:<destination> for a detached checkout")
			}
			dst := headsPrefix + active
			if r.config(branchSection(active), "remote") == name {
				if merge := r.config(branchSection(active), "merge"); strings.HasPrefix(merge, headsPrefix) {
					dst = merge
				}
			}
			raw = []string{headsPrefix + active + ":" + dst}
		}
	}
	specs, err := parseSpecs(raw, true, local)
	if err != nil {
		return nil, err
	}
	byRef := map[string]refUpdate{}
	for _, s := range specs {
		candidates := []string{s.src}
		if strings.Contains(s.src, "*") {
			candidates = keys(local)
		}
		for _, src := range candidates {
			dst, ok := mapPattern(src, s.src, s.dst)
			if !ok {
				continue
			}
			if !pushDestination(dst) {
				return nil, errors.New("invalid push destination")
			}
			if _, ok := byRef[dst]; ok {
				return nil, fmt.Errorf("duplicate push destination %s", dst)
			}
			u := refUpdate{src: src, ref: dst, old: a.refs[dst], force: s.force || opt.has("--force") || opt.has("-f")}
			if src == "" {
				if u.old == "" {
					return nil, fmt.Errorf("no such remote ref: %s", dst)
				}
			} else {
				if src == "HEAD" && active != "HEAD" {
					u.src = headsPrefix + active
				}
				u.tip, err = r.resolve(src)
				if err != nil {
					return nil, err
				}
				if strings.HasPrefix(dst, headsPrefix) {
					if _, err = r.getCommit(u.tip); err != nil {
						return nil, err
					}
				}
			}
			if opt.has("--force-with-lease") {
				leased, err := r.checkLease(name, u, opt["--force-with-lease"])
				if err != nil {
					return nil, err
				}
				u.force = u.force || leased
			}
			if u.tip != "" && u.old != "" && u.tip != u.old && !u.force {
				if strings.HasPrefix(dst, tagsPrefix) {
					return nil, fmt.Errorf("tag already exists: %s", dst)
				}
				if ff, err := r.fastForward(u.old, u.tip); err != nil || !ff {
					return nil, fmt.Errorf("non-fast-forward: %s", dst)
				}
			}
			byRef[dst] = u
		}
	}
	var updates []refUpdate
	for _, ref := range keys(byRef) {
		updates = append(updates, byRef[ref])
	}
	return updates, nil
}

// The same transactional checks apply to a local push and a receive-pack
// batch. Network services retain their default fast-forward-only policy.
func (r *repo) receiveUpdates(updates []refUpdate, network bool) error {
	active, _, err := r.head()
	if err != nil {
		return err
	}
	deletes := map[string]string{}
	var tips []string
	denyDelete := r.boolean("receive", "denydeletes", network)
	denyForced := r.boolean("receive", "denynonfastforwards", network)
	for _, u := range updates {
		if !pushDestination(u.ref) || r.hiddenRef(u.ref, "receive") {
			return errProtocol
		}
		if u.ref == active && (!r.bare || u.tip == "") {
			return errors.New("cannot update a checked-out branch or delete the default branch")
		}
		if u.tip == "" {
			if denyDelete {
				return errors.New("remote denies deletions")
			}
			deletes[u.ref] = u.old
			continue
		}
		if strings.HasPrefix(u.ref, headsPrefix) {
			if _, err = r.getCommit(u.tip); err != nil {
				return err
			}
			if u.old != "" && (denyForced || !network && !u.force) {
				ff, err := r.fastForward(u.old, u.tip)
				if err != nil || !ff {
					return errors.New("non-fast-forward update denied")
				}
			}
		} else if strings.HasPrefix(u.ref, tagsPrefix) && u.old != "" && (denyForced || !network && !u.force) {
			return errors.New("tag update denied")
		}
		tips = append(tips, u.tip)
		if err = r.update(u.ref, u.old, u.tip, "push: "+u.ref); err != nil {
			return err
		}
	}
	if _, err = r.reachable(tips, nil); err != nil {
		return err
	}
	if err = r.deleteRefs(deletes); err != nil {
		return err
	}
	return r.preReceive(updates)
}

func (r *repo) recordPush(name string, updates []refUpdate, setUpstream bool) error {
	specs, err := r.fetchSpecs(name)
	if err != nil {
		return err
	}
	deletes := map[string]string{}
	upstreams := map[string]string{}
	for _, u := range updates {
		for _, m := range specs.mappings(u.ref) {
			if !strings.HasPrefix(m.dst, remotesPrefix) || strings.HasSuffix(m.dst, "/HEAD") {
				continue
			}
			old, err := r.ref(m.dst)
			if err != nil {
				return err
			}
			if old == u.tip {
				continue
			}
			if u.tip == "" {
				deletes[m.dst] = old
				continue
			}
			if err := r.update(m.dst, old, u.tip, "update by push"); err != nil {
				return err
			}
		}
		if setUpstream && u.tip != "" && strings.HasPrefix(u.src, headsPrefix) && strings.HasPrefix(u.ref, headsPrefix) {
			upstreams[branchSection(strings.TrimPrefix(u.src, headsPrefix))] = u.ref
		}
	}
	if err := r.deleteRefs(deletes); err != nil {
		return err
	}
	if len(upstreams) > 0 {
		var tail strings.Builder
		for _, sec := range keys(upstreams) {
			fmt.Fprintf(&tail, "[%s]\n\tremote = %s\n\tmerge = %s\n", sec, name, upstreams[sec])
		}
		return r.editConfig(func(sec, k, v, row string) string {
			if upstreams[sec] != "" && (k == "remote" || k == "merge") {
				return ""
			}
			return row
		}, tail.String())
	}
	return nil
}

func (r *repo) push(remote, active string, raw []string, opt options, w io.Writer) error {
	urls, e := r.remoteURLs(remote, true)
	if e != nil {
		return e
	}
	if r.boolean(remoteSection(remote), "mirror", false) {
		opt["--mirror"] = ""
	}
	defer func() { r.pushURL = "" }()
	for i, loc := range urls {
		r.pushURL = loc
		if e := r.pushOne(remote, active, append([]string(nil), raw...), opt, w); e != nil {
			if len(urls) == 1 {
				return e
			}
			return fmt.Errorf("push destination %d of %d failed, %d already completed: %w", i+1, len(urls), i, e)
		}
	}
	return nil
}
func (r *repo) remoteURLs(name string, push bool) ([]string, error) {
	if push {
		vals, e := r.remoteValues(name, "pushurl")
		if e != nil || len(vals) > 0 {
			return vals, e
		}
	}
	vals, e := r.remoteValues(name, "url")
	if e != nil {
		return nil, e
	}
	if len(vals) == 0 {
		return nil, errors.New("unknown remote")
	}
	return vals, nil
}
func (r *repo) pushOne(remote, active string, raw []string, opt options, w io.Writer) error {
	a, err := r.advertiseRemote(remote, true)
	if err != nil {
		return err
	}
	defer a.close()
	updates, err := r.planPush(remote, active, raw, opt, a)
	if err != nil {
		return err
	}
	var changed []refUpdate
	var tips []string
	upstream := opt.has("-u") || opt.has("--set-upstream")
	for _, u := range updates {
		if upstream && strings.ContainsAny(u.src+u.ref, "\"[]#;") {
			return errors.New("invalid upstream configuration")
		}
		if u.old == u.tip {
			continue
		}
		if a.local != nil && u.ref == a.head && (!a.local.bare || u.tip == "") {
			return errors.New("cannot push to the checked-out branch")
		}
		changed = append(changed, u)
		if u.tip != "" {
			tips = append(tips, u.tip)
		}
	}
	dry := opt.has("-n") || opt.has("--dry-run")
	if !dry && len(changed) > 0 {
		if !opt.has("--no-verify") {
			loc, e := r.remoteLocation(remote, true)
			if e != nil {
				return e
			}
			if e = r.hook("pre-push", r.hookUpdates(changed, true), nil, remote, loc); e != nil {
				return e
			}
		}
		if err = r.pushLFS(remote, tips, a.refs); err != nil {
			return err
		}
	}
	if dry || len(changed) == 0 {
		if err = a.finish(); err != nil {
			return err
		}
	} else if a.local != nil {
		opts, e := r.pushOptions()
		if e != nil {
			return e
		}
		if len(opts) > 0 && !a.local.boolean("receive", "advertisepushoptions", true) {
			return errors.New("remote does not support push-options")
		}
		nonce := a.local.certNonce(time.Now().Unix())
		cert, e := r.pushCert(changed, opts, nonce, nonce != "")
		if e != nil {
			return e
		}
		err = a.local.mutate("receive-pack", func() error {
			if e := a.local.acceptCertificate(cert, changed, opts); e != nil {
				return e
			}
			if err := transfer(r, a.local, tips); err != nil {
				return err
			}
			return a.local.receiveUpdates(changed, false)
		})
		if err == nil {
			a.local.postReceive(changed)
		}
	} else {
		common := map[string]bool{}
		for _, id := range a.refs {
			if common[id] {
				continue
			}
			found, e := r.hasObject(id)
			if e != nil {
				return e
			}
			if found {
				common[id] = true
			}
		}
		ids, e := r.sendObjects(tips, common)
		if e != nil {
			return e
		}
		err = a.peer.push(r, changed, ids, opt.has("--atomic"))
	}
	if err != nil {
		return err
	}
	if !dry && !opt.has("--mirror") {
		err = r.mutate("push", func() error { return r.recordPush(remote, updates, upstream) })
		if err != nil {
			return fmt.Errorf("remote accepted push, local tracking failed: %w", err)
		}
	}
	for _, u := range updates {
		src := "[deleted]"
		if u.tip != "" {
			src = u.tip[:7]
		}
		fmt.Fprintf(w, "%s -> %s/%s\n", src, remote, strings.TrimPrefix(u.ref, headsPrefix))
	}
	return nil
}
