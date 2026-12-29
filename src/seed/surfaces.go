package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// What the screens share: the table of keys, the clipboard, and the way to the editor.

// keyTable is the part of the keymap for one place: key to command.  It is read
// from the file, so that a session started earlier need not know it.
func keyTable(where string) map[string]string {
	table := map[string]string{}
	rows := toSlice(forms(filepath.Join(findRoot(), "src/ext/keys.vau"))[0])[2] // ($define! keymap ($quote rows))
	for _, x := range toSlice(toSlice(rows)[1]) {
		if place := toSlice(x); print(place[0]) == where {
			for _, y := range place[1:] {
				row := toSlice(y)
				table[str(row[0])] = print(row[1])
			}
		}
	}
	return table
}

const jxaCopyImage = `
ObjC.import('AppKit');
ObjC.import('Foundation');
function run(argv) {
  if (argv.length < 1) throw new Error('copy-image: missing path');
  const path = argv[0];
  const ext = (path.split('.').pop() || '').toLowerCase();
  const type = (ext === 'jpg' || ext === 'jpeg') ? 'public.jpeg'
    : (ext === 'tif' || ext === 'tiff') ? 'public.tiff'
    : (ext === 'gif') ? 'com.compuserve.gif' : 'public.png';
  const data = $.NSData.dataWithContentsOfFile(path);
  if (!data) throw new Error('copy-image: cannot read ' + path);
  const board = $.NSPasteboard.generalPasteboard;
  board.clearContents;
  board.declareTypesOwner([type, 'public.file-url'], null);
  if (!board.setDataForType(data, type)) {
    throw new Error('copy-image: pasteboard refused ' + type);
  }
  board.setStringForType($.NSURL.fileURLWithPath(path).absoluteString.js, 'public.file-url');
  return path;
}`

func copyText(body string) error {
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(body)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return fmt.Errorf("%s", s)
		}
		return err
	}
	return nil
}

func copyImage(path string) error {
	out, err := exec.Command("osascript", "-l", "JavaScript", "-e", jxaCopyImage, "--", path).CombinedOutput()
	if err != nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return fmt.Errorf("%s", s)
		}
		return err
	}
	return nil
}

// editorMain hands the editor's words to the editor, which is a program of its own.
// Its views of flow are the flow terminal, which is here.
func editorMain(args []string) {
	if len(args) == 1 {
		switch args[0] {
		case "--actors", "--flow":
			flowTermMain(0)
			return
		case "--trail":
			flowTermMain(1)
			return
		case "--shots", "--recent":
			flowTermMain(2)
			return
		case "--clipboard", "--clips":
			flowTermMain(3)
			return
		case "--outline", "--places":
			flowTermMain(4)
			return
		}
	}
	handOver("editor", args)
}

func locusMain(args []string) { handOver("locus", args) }

// handOver becomes vau-editor, if there is one to run.
func handOver(command string, args []string) {
	path, err := exec.LookPath("vau-editor")
	if err != nil {
		exit(1, "vau "+command+": the editor is a program of its own, vau-editor, and it is not on the path")
	}
	// Its folder is its own, not this vau's.
	os.Unsetenv("VAU_ROOT")
	if err := syscall.Exec(path, append([]string{path, command}, args...), os.Environ()); err != nil {
		exit(1, "vau "+command+":", err)
	}
}
