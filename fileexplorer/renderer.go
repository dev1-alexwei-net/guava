package main

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dev1-alexwei-net/guava/internal/version"
	"github.com/gin-gonic/gin"
)

//go:embed templates/index.html static/bootstrap.min.css static/BOOTSTRAP-LICENSE.txt
var pageFiles embed.FS

type renderer struct {
	page *template.Template
}

func newRenderer() *renderer {
	page := template.New("index.html").Funcs(template.FuncMap{"formatFileSize": formatFileSize})
	return &renderer{page: template.Must(page.ParseFS(pageFiles, "templates/index.html"))}
}

func formatFileSize(size int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	value, unit := float64(size), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d %s", size, units[unit])
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

type pageData struct {
	Theme                string
	Version              string
	Wrap                 string
	PreviewPane          string
	Column               string
	ListingColumn        string
	NextColumn           string
	HomeURL              string
	ThemeToggleURL       string
	WrapToggleURL        string
	PreviewPaneToggleURL string
	ColumnToggleURL      string
	MkdirAction          string
	CreateFileAction     string
	UploadAction         string
	DeleteAction         string
	RenameAction         string
	Current              string
	Breadcrumbs          []breadcrumb
	ParentURL            string
	Items                []pageItem
	Error                string
	Notice               string
	PasteAction          string
	ClipboardMode        string
	ClipboardPath        string
	ClipboardName        string
	MoveForm             bool
	MoveMode             string
	MovePath             string
	MoveName             string
	MoveDestination      string
	MoveReturnPath       string
	MoveAction           string
	MoveDirectories      []directoryChoice
	Editor               bool
	EditorPath           string
	EditorURL            string
	Content              string
	Saved                bool
	PreviewPath          string
	PreviewName          string
	PreviewContent       string
	PreviewNote          string
	PreviewReturnURL     string
	PreviewDownloadURL   string
	ConfirmDelete        bool
	DeletePath           string
	DeleteName           string
	ConfirmRename        bool
	RenamePath           string
	RenameName           string
	ReturnURL            string
}

type breadcrumb struct {
	Name string
	URL  string
}

type directoryChoice struct {
	Path  string
	Label string
}

type pageItem struct {
	Name       string
	Path       string
	URL        string
	PreviewURL string
	// Actions are the primary per-entry actions rendered in order. Secondary
	// actions stay available in the More actions disclosure.
	Actions          []rowAction
	SecondaryActions []rowAction
	IsDir            bool
	Size             int64
}

// rowAction describes one link action rendered on a row. Multi-step
// mutations (rename, delete) run through their dedicated GET/POST flows, so
// every row action is a link to a target page or a dedicated form page.
type rowAction struct {
	// Label is the visible button text.
	Label string
	// Class is the button's CSS class.
	Class string
	// AriaLabel is the accessible label identifying the entry.
	AriaLabel string
	// Href is the link target.
	Href string
}

type previewProblem uint8

const (
	previewAvailable previewProblem = iota
	previewKnownTooLarge
	previewReadTooLarge
	previewUnsupported
)

type previewContent struct {
	text    string
	problem previewProblem
}

func (r *renderer) Render(w io.Writer, data pageData) error {
	return r.page.ExecuteTemplate(w, "index.html", data)
}

// WritePage delegates execution to Gin; template failures are retained in
// c.Errors and abort the context, while the requested status remains explicit.
func (r *renderer) WritePage(c *gin.Context, status int, data pageData) {
	c.HTML(status, "index.html", data)
}

type uiStateContextKey struct{}

// uiState contains only preferences and a validated clipboard selection that
// may persist across explorer navigation.
type uiState struct {
	theme, wrap, pane, column    string
	clipboardMode, clipboardPath string
}

func parseUIState(request *http.Request) uiState {
	state := uiState{column: defaultColumn}
	if request == nil || request.URL == nil {
		return state
	}
	query := request.URL.Query()
	if query.Get("theme") == "dark" {
		state.theme = "dark"
	}
	if query.Get("wrap") == "off" {
		state.wrap = "off"
	}
	if query.Get("pane") == "collapsed" {
		state.pane = "collapsed"
	}
	if width := query.Get("width"); isValidColumn(width) {
		state.column = width
	}
	mode, clipboardPath := query.Get("clipboard_mode"), query.Get("clipboard_path")
	if (mode == "copy" || mode == "cut") && clipboardPath != "" {
		state.clipboardMode, state.clipboardPath = mode, clipboardPath
	}
	return state
}

func requestUIState(request *http.Request) uiState {
	if request != nil {
		if state, ok := request.Context().Value(uiStateContextKey{}).(uiState); ok {
			return state
		}
	}
	return parseUIState(request)
}

// url merges normalized persistent state into a link once, retaining only
// parameters already on the target plus the explicit persistent allowlist.
func (state uiState) url(target string, carryClipboard bool) string {
	if target == "" {
		return ""
	}
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	query := u.Query()
	setStateValue(query, "theme", state.theme, "dark")
	setStateValue(query, "wrap", state.wrap, "off")
	setStateValue(query, "pane", state.pane, "collapsed")
	if state.column != defaultColumn {
		query.Set("width", state.column)
	} else {
		query.Del("width")
	}
	if carryClipboard {
		mode, clipboardPath := state.clipboardMode, state.clipboardPath
		if mode == "" {
			mode, clipboardPath = query.Get("clipboard_mode"), query.Get("clipboard_path")
		}
		if (mode == "copy" || mode == "cut") && clipboardPath != "" {
			query.Set("clipboard_mode", mode)
			query.Set("clipboard_path", clipboardPath)
		} else {
			query.Del("clipboard_mode")
			query.Del("clipboard_path")
		}
	} else {
		query.Del("clipboard_mode")
		query.Del("clipboard_path")
	}
	u.RawQuery = query.Encode()
	return u.String()
}

func setStateValue(query url.Values, key, value, persistentValue string) {
	if value == persistentValue {
		query.Set(key, value)
	} else {
		query.Del(key)
	}
}

func (state uiState) toggleURL(current *url.URL, key string) string {
	u := &url.URL{Path: "/"}
	if current != nil {
		u.Path, u.RawPath, u.RawQuery = current.Path, current.RawPath, current.RawQuery
		if u.Path == "" {
			u.Path = "/"
		}
	}
	switch key {
	case "theme":
		if state.theme == "dark" {
			state.theme = ""
		} else {
			state.theme = "dark"
		}
	case "wrap":
		if state.wrap == "off" {
			state.wrap = ""
		} else {
			state.wrap = "off"
		}
	case "pane":
		if state.pane == "collapsed" {
			state.pane = ""
		} else {
			state.pane = "collapsed"
		}
	case "width":
		state.column = nextColumn(state.column)
	default:
		return u.String()
	}
	return state.url(u.String(), true)
}

func (r *renderer) ForRequest(data pageData, request *http.Request) pageData {
	if request == nil || request.URL == nil {
		return data
	}
	state := requestUIState(request)
	data.Theme = state.theme
	data.Wrap = state.wrap
	data.PreviewPane = state.pane
	data.Column = state.column
	data.ListingColumn = listingColumn(state.column)
	data.NextColumn = nextColumn(state.column)
	data.HomeURL = state.url("/", true)
	data.ThemeToggleURL = state.toggleURL(request.URL, "theme")
	data.WrapToggleURL = state.toggleURL(request.URL, "wrap")
	data.PreviewPaneToggleURL = state.toggleURL(request.URL, "pane")
	data.ColumnToggleURL = state.toggleURL(request.URL, "width")
	data.MkdirAction = state.url("/mkdir", true)
	data.CreateFileAction = state.url("/create-file", true)
	data.UploadAction = state.url("/upload", true)
	data.DeleteAction = state.url("/delete", true)
	data.RenameAction = state.url("/rename", true)
	data.MoveAction = state.url("/move", true)
	data.Notice = request.URL.Query().Get("notice")
	data.ClipboardMode, data.ClipboardPath = state.clipboardMode, state.clipboardPath
	if data.ClipboardMode != "" {
		data.ClipboardName = path.Base(data.ClipboardPath)
		data.PasteAction = state.url(r.MoveURL(data.ClipboardPath, data.ClipboardMode, data.Current, data.Current), true)
	} else {
		data.PasteAction = ""
	}
	data.ParentURL = state.url(data.ParentURL, true)
	data.EditorURL = state.url(data.EditorURL, true)
	data.PreviewReturnURL = state.url(data.PreviewReturnURL, true)
	data.PreviewDownloadURL = state.url(data.PreviewDownloadURL, true)
	data.ReturnURL = state.url(data.ReturnURL, true)
	for i := range data.Breadcrumbs {
		data.Breadcrumbs[i].URL = state.url(data.Breadcrumbs[i].URL, true)
	}
	for i := range data.Items {
		item := &data.Items[i]
		item.URL = state.url(item.URL, true)
		item.PreviewURL = state.url(item.PreviewURL, true)
		for a := range item.Actions {
			item.Actions[a].Href = state.url(item.Actions[a].Href, true)
		}
		for a := range item.SecondaryActions {
			item.SecondaryActions[a].Href = state.url(item.SecondaryActions[a].Href, true)
		}
	}
	return data
}

// previewColumns are the discrete large-screen preview column widths offered
// by the width control, in cycle order from narrowest to widest. The
// directory listing takes the remainder of Bootstrap's twelve-column row, so
// the two always share the full row.
var previewColumns = []string{"4", "5", "6", "8", "9"}

// defaultColumn is the preview width of the current layout (col-lg-5); it
// stays out of the URL the way the other defaults do.
const defaultColumn = "5"

func isValidColumn(width string) bool {
	for _, candidate := range previewColumns {
		if candidate == width {
			return true
		}
	}
	return false
}

// listingColumn reports the width the directory listing takes while the
// preview column takes width: together they must fill the twelve-column row.
func listingColumn(width string) string {
	value, err := strconv.Atoi(width)
	if err != nil || value < 1 || value > 11 {
		return strconv.Itoa(12 - 5)
	}
	return strconv.Itoa(12 - value)
}

// nextColumn reports the width that follows width in the cycle, wrapping from
// the widest back to the narrowest.
func nextColumn(width string) string {
	for i, candidate := range previewColumns {
		if candidate == width {
			return previewColumns[(i+1)%len(previewColumns)]
		}
	}
	return previewColumns[0]
}

func (r *renderer) Directory(current string, entries []Entry, pageError string) pageData {
	data := pageData{
		Current:     current,
		Version:     version.SemVer,
		Breadcrumbs: r.Breadcrumbs(current),
		ParentURL:   r.ParentURL(current),
		Items:       make([]pageItem, 0, len(entries)),
		Error:       pageError,
	}
	for _, entry := range entries {
		item := pageItem{
			Name:             entry.Name,
			Path:             entry.Path,
			URL:              r.ItemURL(entry.Path, entry.IsDir),
			Actions:          r.entryActions(entry),
			SecondaryActions: r.entrySecondaryActions(entry),
			IsDir:            entry.IsDir,
			Size:             entry.Size,
		}
		if !entry.IsDir {
			item.PreviewURL = "/preview/" + r.EscapedPath(entry.Path)
		}
		data.Items = append(data.Items, item)
	}
	return data
}

// entryActions returns the primary actions for an entry, in display order.
// Files offer Edit in addition to the shared Rename and Delete. Each action
// is a link; Rename and Delete open their dedicated form pages. Each carries
// an aria-label of the form "<verb> <entry>" so actions label consistently
// across rows.
func (r *renderer) entryActions(entry Entry) []rowAction {
	var actions []rowAction
	if !entry.IsDir {
		actions = append(actions, rowAction{Label: "Edit", Class: "btn btn-outline-primary btn-sm", AriaLabel: "Edit " + entry.Name, Href: r.EditorURL(entry.Path)})
	}
	actions = append(actions,
		rowAction{Label: "Rename", Class: "btn btn-outline-secondary btn-sm", AriaLabel: "Rename " + entry.Name, Href: "/rename/" + r.EscapedPath(entry.Path)},
		rowAction{Label: "Delete", Class: "btn btn-outline-danger btn-sm", AriaLabel: "Delete " + entry.Name, Href: "/confirm-delete/" + r.EscapedPath(entry.Path)},
	)
	return actions
}

// entrySecondaryActions returns actions that remain available without taking
// space in the primary row controls. Keep this separate from entryActions so
// future file operations can extend the More actions disclosure independently.
func (r *renderer) entrySecondaryActions(entry Entry) []rowAction {
	if entry.IsDir {
		return nil
	}
	return []rowAction{
		{Label: "Download", Class: "btn btn-outline-secondary btn-sm", AriaLabel: "Download " + entry.Name, Href: r.ItemURL(entry.Path, false) + "?download=1"},
		{Label: "Copy", Class: "btn btn-outline-secondary btn-sm", AriaLabel: "Copy " + entry.Name, Href: "/clipboard/copy/" + r.EscapedPath(entry.Path)},
		{Label: "Cut", Class: "btn btn-outline-secondary btn-sm", AriaLabel: "Cut " + entry.Name, Href: "/clipboard/cut/" + r.EscapedPath(entry.Path)},
		{Label: "Move…", Class: "btn btn-outline-secondary btn-sm", AriaLabel: "Choose a destination for " + entry.Name, Href: "/move/" + r.EscapedPath(entry.Path)},
	}
}

func (r *renderer) Editor(rel, content string, saved bool) pageData {
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	cancelURL := r.ParentURL(rel)
	if cancelURL == "" {
		cancelURL = "/"
	}
	return pageData{
		Editor:      true,
		Version:     version.SemVer,
		EditorPath:  rel,
		EditorURL:   r.EditorURL(rel),
		Content:     content,
		ParentURL:   cancelURL,
		Breadcrumbs: r.Breadcrumbs(parent),
		Saved:       saved,
	}
}

func (r *renderer) DeleteConfirmation(rel string) pageData {
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	return pageData{
		ConfirmDelete: true,
		Version:       version.SemVer,
		DeletePath:    rel,
		DeleteName:    path.Base(rel),
		ReturnURL:     r.ParentURL(rel),
	}
}

// RenameConfirmation builds the dedicated rename page for an entry, mirroring
// DeleteConfirmation: GET presents the form, POST /rename commits it.
func (r *renderer) RenameConfirmation(rel string) pageData {
	return pageData{
		ConfirmRename: true,
		Version:       version.SemVer,
		RenamePath:    rel,
		RenameName:    path.Base(rel),
		ReturnURL:     r.ParentURL(rel),
	}
}

// MoveForm builds the dedicated destination-selection page for a file operation.
func (r *renderer) MoveForm(rel, mode, destination, returnPath string, directories []directoryChoice, pageError string) pageData {
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	returnURL := r.ItemURL(returnPath, true)
	if returnPath == "" || returnPath == "." {
		returnURL = "/"
	}
	return pageData{
		MoveForm:        true,
		MoveMode:        mode,
		Version:         version.SemVer,
		MovePath:        rel,
		MoveName:        path.Base(rel),
		MoveDestination: destination,
		MoveReturnPath:  returnPath,
		MoveDirectories: directories,
		Error:           pageError,
		ReturnURL:       returnURL,
		Breadcrumbs:     r.Breadcrumbs(parent),
	}
}

// MoveURL opens the dedicated destination form for a copied or cut file.
func (r *renderer) MoveURL(source, mode, destination, returnPath string) string {
	if destination == "" {
		destination = "."
	}
	if returnPath == "" {
		returnPath = "."
	}
	query := url.Values{"mode": {mode}, "destination": {destination}, "return": {returnPath}}
	return "/move/" + r.EscapedPath(source) + "?" + query.Encode()
}

func (r *renderer) Preview(data *pageData, current, rel string, preview previewContent) {
	if rel == "" {
		return
	}
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	if parent != current {
		return
	}
	data.PreviewPath = rel
	data.PreviewName = path.Base(rel)
	data.PreviewReturnURL = r.ItemURL(parent, true)
	data.PreviewDownloadURL = r.ItemURL(rel, false) + "?download=1"
	data.PreviewContent = preview.text
	switch preview.problem {
	case previewKnownTooLarge:
		data.PreviewNote = "This file is too large to preview (maximum 512 KiB). Download it instead."
	case previewReadTooLarge:
		data.PreviewNote = "This file is too large to preview. Download it instead."
	case previewUnsupported:
		data.PreviewNote = "This file does not appear to be UTF-8 text or BOM-marked UTF-16 text, so it cannot be previewed. Download it instead."
	}
}

func (r *renderer) Error(message string) pageData {
	return pageData{Error: message, Version: version.SemVer}
}

func (r *renderer) Breadcrumbs(current string) []breadcrumb {
	if current == "" {
		return nil
	}
	parts := strings.Split(current, "/")
	crumbs := make([]breadcrumb, 0, len(parts))
	var accumulated []string
	for _, part := range parts {
		accumulated = append(accumulated, part)
		crumbs = append(crumbs, breadcrumb{Name: part, URL: r.ItemURL(strings.Join(accumulated, "/"), true)})
	}
	return crumbs
}

func (r *renderer) ParentURL(current string) string {
	if current == "" {
		return ""
	}
	parent := path.Dir(current)
	if parent == "." {
		return "/"
	}
	return r.ItemURL(parent, true)
}

func (r *renderer) EscapedPath(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (r *renderer) ItemURL(rel string, isDir bool) string {
	prefix := "/f/"
	if isDir {
		prefix = "/d/"
	}
	return prefix + r.EscapedPath(rel)
}

func (r *renderer) EditorURL(rel string) string {
	return "/edit/" + r.EscapedPath(rel)
}
