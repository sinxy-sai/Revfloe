package vcs

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Publish only complete output, never truncate an existing path on failure.
func streamOutput(name string, w io.Writer, emit func(io.Writer) error) error {
	if name == "" || name == "-" {
		return emit(w)
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".revfloe-export-*")
	if err != nil {
		return err
	}
	defer discardTemp(f)
	if err = emit(f); err != nil {
		return err
	}
	if err = finishTemp(f); err != nil {
		return err
	}
	return os.Link(f.Name(), name)
}
func (r *repo) archiveCommand(a []string, opt options, w io.Writer) error {
	if len(a) < 1 {
		return errors.New("archive requires a revision")
	}
	id, err := r.resolve(a[0])
	if err != nil {
		return err
	}
	files, err := r.files(id)
	if err != nil {
		return err
	}
	if err = r.checkSnapshot(files); err != nil {
		return err
	}
	name := opt.get("-o", opt["--output"])
	format := opt["--format"]
	prefix := opt["--prefix"]
	if prefix != "" && (!filepath.IsLocal(prefix) || strings.ContainsAny(prefix, ":\\") || unsafeText(prefix) || strings.Contains("/"+prefix+"/", "/../")) {
		return errors.New("invalid archive prefix")
	}
	if format == "" {
		switch {
		case strings.HasSuffix(name, ".zip"):
			format = "zip"
		case strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tgz"):
			format = "tar.gz"
		default:
			format = "tar"
		}
	}
	stamp := time.Unix(0, 0).UTC()
	if c, e := r.peel(id, "commit"); e == nil {
		id = c
		o, err := r.read(c)
		if err != nil {
			return err
		}
		fields := strings.Fields(field(o.data, "committer"))
		if len(fields) > 2 {
			if n, e := strconv.ParseInt(fields[len(fields)-2], 10, 64); e == nil {
				stamp = time.Unix(n, 0).UTC()
			}
		}
	}
	selected := snapshot{}
	attrs := r.attributesFor(files, fromTree)
	match, err := r.workSelection(a[1:])
	if err != nil {
		return err
	}
	for p, e := range files {
		if !match(p) {
			continue
		}
		ignored := false
		for q := p; q != "."; q = path.Dir(q) {
			attr, err := attrs.collect(q)
			if err != nil {
				return err
			}
			if attr["export-ignore"] == "+" {
				ignored = true
				break
			}
		}
		if !ignored {
			selected[p] = e
		}
	}
	if len(selected) == 0 && len(a) > 1 {
		return errors.New("no matching paths")
	}
	if err = r.prefetchFiles(selected, nil); err != nil {
		return err
	}
	return streamOutput(name, w, func(dst io.Writer) error {
		var z *zip.Writer
		var t *tar.Writer
		var gz *gzip.Writer
		switch format {
		case "zip":
			z = zip.NewWriter(dst)
			if err = z.SetComment(id); err != nil {
				return err
			}
		case "tar":
			t = tar.NewWriter(dst)
		case "tar.gz", "tgz":
			gz = gzip.NewWriter(dst)
			t = tar.NewWriter(gz)
		default:
			return errors.New("unsupported archive format")
		}
		for _, p := range keys(selected) {
			e := selected[p]
			target := prefix + p
			var b []byte
			mode := os.FileMode(e.mode & 0777)
			if e.mode == 0160000 {
				target += "/"
				mode = os.ModeDir | 0755
			} else {
				o, err := r.read(e.id)
				if err != nil {
					return err
				}
				if o.kind != "blob" {
					return errors.New("expected archive blob")
				}
				b = o.data
				if e.mode == 0120000 {
					mode = os.ModeSymlink | 0777
				}
			}
			var out io.Writer
			if z != nil {
				hdr := &zip.FileHeader{Name: target, Method: zip.Deflate, Modified: stamp}
				hdr.SetMode(mode)
				out, err = z.CreateHeader(hdr)
			} else {
				hdr := &tar.Header{Name: target, Size: int64(len(b)), Mode: int64(mode.Perm()), ModTime: stamp, Typeflag: tar.TypeReg}
				if mode.IsDir() {
					hdr.Typeflag = tar.TypeDir
				}
				if mode&os.ModeSymlink != 0 {
					hdr.Typeflag = tar.TypeSymlink
					hdr.Linkname = string(b)
					hdr.Size = 0
					b = nil
				}
				err = t.WriteHeader(hdr)
				out = t
			}
			if err != nil {
				return err
			}
			if len(b) > 0 {
				if _, err = out.Write(b); err != nil {
					return err
				}
			}
		}
		if z != nil {
			return z.Close()
		}
		if err = t.Close(); err != nil {
			return err
		}
		if gz != nil {
			return gz.Close()
		}
		return nil
	})
}
