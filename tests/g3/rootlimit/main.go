// Rootlimit shows the os.Root limit documented in the README: on QNX a
// Root's descriptor follows its directory's name, so when the directory, or
// one above it, is renamed and its name given to a symbolic link, the Root
// reads through the link. On Linux and macOS every read prints "inside".
package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	d, err := os.MkdirTemp("", "rootlimit-")
	must(err)
	defer os.RemoveAll(d)
	for _, dir := range []string{"root/sub", "outside", "up/root", "other/root"} {
		must(os.MkdirAll(filepath.Join(d, dir), 0700))
	}
	must(os.WriteFile(filepath.Join(d, "root/marker"), []byte("inside"), 0600))
	must(os.WriteFile(filepath.Join(d, "root/sub/marker"), []byte("inside"), 0600))
	must(os.WriteFile(filepath.Join(d, "outside/marker"), []byte("outside"), 0600))
	must(os.WriteFile(filepath.Join(d, "up/root/marker"), []byte("inside"), 0600))
	must(os.WriteFile(filepath.Join(d, "other/root/marker"), []byte("outside"), 0600))

	root, err := os.OpenRoot(filepath.Join(d, "root"))
	must(err)
	defer root.Close()
	sub, err := root.OpenRoot("sub")
	must(err)
	defer sub.Close()

	must(os.Rename(filepath.Join(d, "root/sub"), filepath.Join(d, "root/sub-moved")))
	must(os.Symlink(filepath.Join(d, "outside"), filepath.Join(d, "root/sub")))
	b, err := sub.ReadFile("marker")
	fmt.Printf("Root from Root.OpenRoot, after its directory is swapped: %q %v\n", b, err)

	must(os.Rename(filepath.Join(d, "root"), filepath.Join(d, "root-moved")))
	must(os.Symlink(filepath.Join(d, "outside"), filepath.Join(d, "root")))
	b, err = root.ReadFile("marker")
	fmt.Printf("Root after its directory is swapped: %q %v\n", b, err)

	lower, err := os.OpenRoot(filepath.Join(d, "up/root"))
	must(err)
	defer lower.Close()
	must(os.Rename(filepath.Join(d, "up"), filepath.Join(d, "up-moved")))
	must(os.Symlink(filepath.Join(d, "other"), filepath.Join(d, "up")))
	b, err = lower.ReadFile("marker")
	fmt.Printf("Root after a directory above it is swapped: %q %v\n", b, err)
}
