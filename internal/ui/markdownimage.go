package ui

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/reed/acp-gui/internal/files"
)

var (
	// errMarkdownImageRemote keeps a reply from turning into a network
	// request: only pictures on this computer are drawn.
	errMarkdownImageRemote = errors.New("only local images are shown")
	// errMarkdownImageEmpty means an image had no address at all.
	errMarkdownImageEmpty = errors.New("the image has no path")
	// errMarkdownImageRoot means a relative address had no workspace to be
	// relative to.
	errMarkdownImageRoot = errors.New("a relative image needs a workspace")
)

// chatMarkdown returns the Markdown options of chat's replies. Each chat keeps
// its own, because Options caches every picture it decoded by address: one
// shared set would draw the first project's docs/shot.png for the same relative
// path in the next project, and a screenshot an agent rewrites at the same path
// would stay the old one for as long as the window runs. Everything else (the
// theme, the mermaid hook, reveal) is taken from a.MD on every call, so the app
// keeps one place to configure Markdown.
//
// A chat's options are created on its first frame, so a Chat made without New
// (as tests do) still renders.
func (a *App) chatMarkdown(chat *Chat) *markdown.Options {
	if a == nil {
		return nil
	}
	if chat == nil {
		return &a.MD
	}
	if chat.md == nil {
		chat.md = &markdown.Options{LoadImage: markdownImageLoader(chat.Workspace)}
	}
	syncMarkdownOptions(chat.md, &a.MD)
	return chat.md
}

// syncMarkdownOptions gives dst the settings of src but not the pictures: those
// belong to dst's workspace. Options keeps its cache in an unexported sync.Map,
// so the struct cannot be assigned and every field is taken over by name; a
// field added to markdown.Options shows up here until it is listed.
func syncMarkdownOptions(dst, src *markdown.Options) {
	dst.Theme = src.Theme
	dst.Extensions = src.Extensions
	dst.LinkMenu = src.LinkMenu
	dst.OnLink = src.OnLink
	dst.LinkIcon = src.LinkIcon
	dst.LinkColor = src.LinkColor
	dst.Anchor = src.Anchor
	dst.AnchorVersion = src.AnchorVersion
	dst.AnchorBlock = src.AnchorBlock
	dst.OnTask = src.OnTask
	dst.Resolve = src.Resolve
	dst.CodeLink = src.CodeLink
	dst.Preview = src.Preview
	dst.CodeBlock = src.CodeBlock
	dst.Code = src.Code
	dst.WrapCode = src.WrapCode
	dst.Math = src.Math
	dst.InlineMath = src.InlineMath
	dst.HTML = src.HTML
	dst.Block = src.Block
	dst.Reveal = src.Reveal
	dst.ShareSelection = src.ShareSelection
}

// markdownImageLoader loads a picture a reply links to, resolving a relative
// address against the workspace it belongs to. Agents name screenshots both
// ways, inside the project and in a temp folder, so ~ and absolute paths work;
// remote addresses do not, and a file the viewer would refuse (too large, a
// symbolic link, missing) shows its description instead of a broken picture.
func markdownImageLoader(root string) func(string) (mui.ImageSource, error) {
	return func(address string) (mui.ImageSource, error) {
		path, err := markdownImagePath(root, address)
		if err != nil {
			return nil, err
		}
		data, err := files.ReadImageFile(path)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(filepath.Ext(path), ".svg") {
			return parseViewerSVG(data)
		}
		return mui.DecodeBitmap(data)
	}
}

// markdownImagePath turns the address of a Markdown image into an absolute path
// on this computer: a relative path sits in root, ~ is the home folder, and a
// file: address drops its scheme. Anything that names another computer over the
// network is refused, so a reply cannot make the app fetch a URL.
func markdownImagePath(root, address string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", errMarkdownImageEmpty
	}
	switch {
	case strings.HasPrefix(address, "file://"):
		address = strings.TrimPrefix(address, "file://")
	case strings.HasPrefix(address, "file:"):
		address = strings.TrimPrefix(address, "file:")
	case strings.Contains(address, "://"), strings.HasPrefix(address, "data:"):
		return "", errMarkdownImageRemote
	}
	// Markdown escapes a space as %20; a path that is not escaped keeps its
	// percent signs.
	if decoded, err := url.PathUnescape(address); err == nil {
		address = decoded
	}
	if address == "~" || strings.HasPrefix(address, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		address = filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(address, "~")))
	}
	address = filepath.FromSlash(address)
	if !filepath.IsAbs(address) {
		root = strings.TrimSpace(root)
		if !filepath.IsAbs(root) {
			return "", errMarkdownImageRoot
		}
		address = filepath.Join(root, address)
	}
	return filepath.Clean(address), nil
}
