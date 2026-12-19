package filesystem

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	. "github.com/franela/goblin"
	"github.com/mholt/archives"
)

func TestArchive_Stream(t *testing.T) {
	g := Goblin(t)
	fs, rfs := NewFs()

	g.Describe("Archive", func() {
		g.AfterEach(func() {
			// Reset the filesystem after each run.
			_ = fs.TruncateRootDirectory()
		})

		g.It("creates archive with intended files", func() {
			g.Assert(fs.CreateDirectory("test", "/")).IsNil()
			g.Assert(fs.CreateDirectory("test2", "/")).IsNil()

			r := strings.NewReader("hello, world!\n")
			err := fs.Write("test/file.txt", r, r.Size(), 0o644)
			g.Assert(err).IsNil()

			r = strings.NewReader("hello, world!\n")
			err = fs.Write("test2/file.txt", r, r.Size(), 0o644)
			g.Assert(err).IsNil()

			r = strings.NewReader("hello, world!\n")
			err = fs.Write("test_file.txt", r, r.Size(), 0o644)
			g.Assert(err).IsNil()

			r = strings.NewReader("hello, world!\n")
			err = fs.Write("test_file.txt.old", r, r.Size(), 0o644)
			g.Assert(err).IsNil()

			a := &Archive{
				Filesystem: fs,
				Files: []string{
					"test",
					"test_file.txt",
				},
			}

			// Create the archive.
			archivePath := filepath.Join(rfs.root, "archive.tar.gz")
			g.Assert(a.Create(context.Background(), archivePath)).IsNil()

			// Ensure the archive exists.
			_, err = os.Stat(archivePath)
			g.Assert(err).IsNil()

			// Open the archive.
			genericFs, err := archives.FileSystem(context.Background(), archivePath, nil)
			g.Assert(err).IsNil()

			// Assert that we are opening an archive.
			afs, ok := genericFs.(iofs.ReadDirFS)
			g.Assert(ok).IsTrue()

			// Get the names of the files recursively from the archive.
			files, err := getFiles(afs, ".")
			g.Assert(err).IsNil()

			// Ensure the files in the archive match what we are expecting.
			expected := []string{
				"test_file.txt",
				"test/file.txt",
			}

			// Sort the slices to ensure the comparison never fails if the
			// contents are sorted differently.
			sort.Strings(expected)
			sort.Strings(files)

			g.Assert(files).Equal(expected)
		})

		g.It("preserves the relative paths of symlinks with duplicate base names", func() {
			for _, prefix := range []string{"prefix-a", "prefix-b"} {
				g.Assert(fs.CreateDirectory("drive_c", prefix)).IsNil()
				g.Assert(fs.CreateDirectory("dosdevices", prefix)).IsNil()
				g.Assert(fs.Symlink("../drive_c", filepath.Join(prefix, "dosdevices", "c:"))).IsNil()
			}

			archivePath := filepath.Join(rfs.root, "archive.tar.gz")
			g.Assert((&Archive{Filesystem: fs}).Create(context.Background(), archivePath)).IsNil()

			f, err := os.Open(archivePath)
			g.Assert(err).IsNil()
			defer f.Close()

			gz, err := gzip.NewReader(f)
			g.Assert(err).IsNil()
			defer gz.Close()

			links := make(map[string]string)
			linkCount := 0
			tr := tar.NewReader(gz)
			for {
				h, err := tr.Next()
				if err == io.EOF {
					break
				}
				g.Assert(err).IsNil()
				if h.Typeflag == tar.TypeSymlink {
					linkCount++
					links[h.Name] = h.Linkname
				}
			}

			g.Assert(linkCount).Equal(2)
			g.Assert(links).Equal(map[string]string{
				"prefix-a/dosdevices/c:": "../drive_c",
				"prefix-b/dosdevices/c:": "../drive_c",
			})
		})

		g.It("creates and extracts nested symlinks into an empty filesystem", func() {
			links := map[string]string{
				".wine/dosdevices/c:":               "../drive_c",
				"prefixes/game/.wine/dosdevices/c:": "../drive_c",
			}
			for name, target := range links {
				g.Assert(fs.CreateDirectory("drive_c", filepath.Dir(filepath.Dir(name)))).IsNil()
				g.Assert(fs.CreateDirectory("dosdevices", filepath.Dir(filepath.Dir(name)))).IsNil()
				g.Assert(fs.Symlink(target, name)).IsNil()
			}

			archivePath := filepath.Join(rfs.root, "archive.tar.gz")
			g.Assert((&Archive{Filesystem: fs}).Create(context.Background(), archivePath)).IsNil()

			destination, destinationRoot := NewFs()
			defer os.RemoveAll(destinationRoot.root)

			archive, err := os.Open(archivePath)
			g.Assert(err).IsNil()
			defer archive.Close()
			g.Assert(destination.ExtractStreamUnsafe(context.Background(), "/", archive)).IsNil()

			for name, expectedTarget := range links {
				fullPath := filepath.Join(destination.Path(), name)
				info, err := os.Lstat(fullPath)
				g.Assert(err).IsNil()
				g.Assert(info.Mode()&iofs.ModeSymlink != 0).IsTrue()

				target, err := os.Readlink(fullPath)
				g.Assert(err).IsNil()
				g.Assert(target).Equal(expectedTarget)
			}

			// Extraction is deliberately not idempotent: an existing symlink must
			// remain an error rather than being silently overwritten or accepted.
			// Failed transfer cleanup is responsible for making retries start clean.
			archive, err = os.Open(archivePath)
			g.Assert(err).IsNil()
			defer archive.Close()
			err = destination.ExtractStreamUnsafe(context.Background(), "/", archive)
			g.Assert(err).IsNotNil()
			g.Assert(strings.Contains(err.Error(), ".wine/dosdevices/c:")).IsTrue()
		})
	})
}

func getFiles(f iofs.ReadDirFS, name string) ([]string, error) {
	var v []string

	entries, err := f.ReadDir(name)
	if err != nil {
		return nil, err
	}

	for _, e := range entries {
		entryName := e.Name()
		if name != "." {
			entryName = filepath.Join(name, entryName)
		}

		if e.IsDir() {
			files, err := getFiles(f, entryName)
			if err != nil {
				return nil, err
			}

			if files == nil {
				return nil, nil
			}

			v = append(v, files...)
			continue
		}

		v = append(v, entryName)
	}

	return v, nil
}
