package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type Catalog struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Hash string `json:"root_hash"`
}

type Bundle struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type FileItem struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type Message struct {
	ID          string `json:"id"`
	AuthorID    string `json:"author_id"`
	RecipientID string `json:"recipient_id"`
	Content     string `json:"content"`
	Time        int64  `json:"created_at"`
}

type Peer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Latency string `json:"latency"`
	Route   string `json:"route"`
	Trust   string `json:"trust"`
}

type ActiveDownload struct {
	FileID           string   `json:"file_id"`
	FileName         string   `json:"file_name"`
	TotalChunks      int      `json:"total_chunks"`
	DownloadedChunks int      `json:"downloaded_chunks"`
	Status           string   `json:"status"`
	Peers            []string `json:"peers"`
}

type NodeTelemetry struct {
	NodeID       string
	NodeName     string
	DialAddr     string
	CASChunks    int
	CASBytes     int64
	CASLimitGB   int
	CatalogCount int
	FileCount    int
	ActivePeers  int
	PeerCount    int
	UptimeSecs   int
}

type statusBannerMsg string

type model struct {
	width  int
	height int

	input textinput.Model
	err   error

	// Data
	messages    []Message
	catalogs    []Catalog
	bundles     []Bundle
	files       []FileItem
	bundleChain []Bundle
	activeCat   *Catalog
	meshPeers   []Peer
	downloads   map[string]ActiveDownload
	telemetry   NodeTelemetry
	statusMsg   string
	sse         sseSub

	// UI State
	cursor   int // index of the active list item
	tabIndex int // 0: Chat, 1: Mesh, 2: Swarm, 3: Node Info
}

type sseMsg struct {
	Event string
	Data  string
}

type sseSub struct {
	scanner *bufio.Scanner
	body    io.ReadCloser
}

func startSSE() tea.Msg {
	resp, err := http.Get(apiUrl + "/api/events")
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	return sseSub{scanner: scanner, body: resp.Body}
}

func nextSSE(sub sseSub) tea.Cmd {
	return func() tea.Msg {
		var event, data string
		for sub.scanner.Scan() {
			line := sub.scanner.Text()
			if line == "" {
				if event != "" {
					return sseMsg{Event: event, Data: data}
				}
				continue
			}
			if len(line) > 6 && line[:6] == "event:" {
				event = strings.TrimSpace(line[6:])
			} else if len(line) > 5 && line[:5] == "data:" {
				data = strings.TrimSpace(line[5:])
			}
		}
		if sub.body != nil {
			sub.body.Close()
		}
		if err := sub.scanner.Err(); err != nil {
			return err
		}
		return nil // EOF
	}
}

// Styling tokens
var (
	leftPaneStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("202")). // Amber
			Padding(1)

	rightPaneStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("42")). // Cyan
			Padding(1)

	activeTabStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("0")).
			Background(lipgloss.Color("42")). // Cyan bg
			Padding(0, 1).
			Bold(true).
			MarginRight(1)

	inactiveTabStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("240")). // Dark gray
			Padding(0, 1).
			MarginRight(1)

	headerStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("202")). // Amber
			Bold(true).
			MarginBottom(1)

	selectedItemStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("42")). // Cyan select highlighting
				Background(lipgloss.Color("236")).
				Bold(true)

	itemStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("250"))

	systemStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	msgAuthorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("202")).Bold(true)
	msgTextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	successStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("46")) // Green
)

func LaunchTUI() {
	ti := textinput.New()
	ti.Placeholder = "Transmit message..."
	ti.Focus()
	ti.CharLimit = 256
	ti.Width = 50

	m := model{
		input: ti,
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Printf("Alas, there's been an error: %v", err)
	}
}

// -- Commands --

type tickMsg time.Time

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second*2, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func fetchMessagesCmd() tea.Msg {
	resp, err := http.Get(apiUrl + "/api/chat")
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bad status: %d", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	var messages []Message
	json.Unmarshal(body, &messages)

	if len(messages) > 15 {
		messages = messages[len(messages)-15:]
	}
	return messages
}

type catalogsMsg []Catalog

func fetchCatalogsCmd() tea.Msg {
	resp, err := http.Get(apiUrl + "/api/catalogs")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var cats []Catalog
	json.Unmarshal(body, &cats)
	return catalogsMsg(cats)
}

type contentMsg struct {
	Bundles []Bundle
	Files   []FileItem
}

func fetchContentCmd(catalogID string, bundleID string) tea.Cmd {
	return func() tea.Msg {
		endpoint := fmt.Sprintf("%s/api/catalogs/%s", apiUrl, catalogID)
		if bundleID != "" {
			endpoint = fmt.Sprintf("%s/api/bundles/%s", apiUrl, bundleID)
		}

		resp, err := http.Get(endpoint)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		body, _ := io.ReadAll(resp.Body)
		var data struct {
			Bundles []Bundle   `json:"bundles"`
			Files   []FileItem `json:"files"`
		}
		json.Unmarshal(body, &data)
		return contentMsg{Bundles: data.Bundles, Files: data.Files}
	}
}

func importURLCmd(urlStr string) tea.Cmd {
	return func() tea.Msg {
		payload := map[string]string{"url": urlStr}
		body, _ := json.Marshal(payload)
		resp, err := http.Post(apiUrl+"/api/import/url", "application/json", bytes.NewBuffer(body))
		if err != nil {
			return fmt.Errorf("import error: %w", err)
		}
		defer resp.Body.Close()
		return fetchCatalogsCmd()
	}
}

func fetchTelemetryCmd() tea.Msg {
	var t NodeTelemetry
	if resp, err := http.Get(apiUrl + "/api/info"); err == nil {
		var info map[string]interface{}
		if json.NewDecoder(resp.Body).Decode(&info) == nil {
			if v, ok := info["node_id"].(string); ok {
				t.NodeID = v
			}
			if v, ok := info["node_name"].(string); ok {
				t.NodeName = v
			}
			if v, ok := info["dial_addr"].(string); ok {
				t.DialAddr = v
			}
		}
		resp.Body.Close()
	}
	if resp, err := http.Get(apiUrl + "/api/stats"); err == nil {
		var st map[string]float64
		if json.NewDecoder(resp.Body).Decode(&st) == nil {
			t.CASChunks = int(st["cas_chunks"])
			t.CASBytes = int64(st["cas_bytes"])
			t.CASLimitGB = int(st["cas_limit_gb"])
			t.CatalogCount = int(st["catalog_count"])
			t.FileCount = int(st["file_count"])
			t.ActivePeers = int(st["active_peers"])
			t.PeerCount = int(st["peer_count"])
			t.UptimeSecs = int(st["uptime_seconds"])
		}
		resp.Body.Close()
	}
	return t
}

func dialPeerCmd(multiaddrStr string) tea.Cmd {
	return func() tea.Msg {
		body, _ := json.Marshal(map[string]string{"multiaddr": strings.TrimSpace(multiaddrStr)})
		resp, err := http.Post(apiUrl+"/api/peers/connect", "application/json", bytes.NewBuffer(body))
		if err != nil {
			return statusBannerMsg("Dial failed: " + err.Error())
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			return statusBannerMsg("Dial failed: " + strings.TrimSpace(string(b)))
		}
		return statusBannerMsg("Connected to peer: " + strings.TrimSpace(multiaddrStr))
	}
}

func searchVaultCmd(query string) tea.Cmd {
	return func() tea.Msg {
		resp, err := http.Get(apiUrl + "/api/search?q=" + url.QueryEscape(strings.TrimSpace(query)))
		if err != nil {
			return statusBannerMsg("Search error: " + err.Error())
		}
		defer resp.Body.Close()
		var res struct {
			Catalogs []Catalog  `json:"catalogs"`
			Bundles  []Bundle   `json:"bundles"`
			Files    []FileItem `json:"files"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			return statusBannerMsg("Search decode error: " + err.Error())
		}
		return statusBannerMsg(fmt.Sprintf("Search %q: %d catalogs, %d folders, %d files", strings.TrimSpace(query), len(res.Catalogs), len(res.Bundles), len(res.Files)))
	}
}

// -- TEA Methods --

func (m model) Init() tea.Cmd {
	return tea.Batch(
		textinput.Blink,
		func() tea.Msg { return fetchMessagesCmd() },
		func() tea.Msg { return fetchCatalogsCmd() },
		fetchTelemetryCmd,
		startSSE,
	)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "left":
			if m.tabIndex > 0 {
				m.tabIndex--
			} else {
				m.tabIndex = 3
			}
			if m.tabIndex == 3 {
				cmds = append(cmds, fetchTelemetryCmd)
			}
		case "right", "tab":
			if m.tabIndex < 3 {
				m.tabIndex++
			} else {
				m.tabIndex = 0
			}
			if m.tabIndex == 3 {
				cmds = append(cmds, fetchTelemetryCmd)
			}
		case "down":
			max := len(m.catalogs) - 1
			if m.activeCat != nil {
				max = len(m.bundles) + len(m.files)
			}
			if m.cursor < max {
				m.cursor++
			}
		case "enter":
			// Handle Input Chat override first if focused, wait no, input always reacts to enter if typing.
			// Actually we have a single pane. Let's make "enter" send chat IF input has text.
			if m.input.Value() != "" {
				msgText := m.input.Value()
				m.input.SetValue("")

				if strings.HasPrefix(msgText, "/import ") {
					cmds = append(cmds, importURLCmd(strings.TrimPrefix(msgText, "/import ")))
				} else if strings.HasPrefix(msgText, "/dial ") {
					cmds = append(cmds, dialPeerCmd(strings.TrimPrefix(msgText, "/dial ")))
				} else if strings.HasPrefix(msgText, "/search ") {
					cmds = append(cmds, searchVaultCmd(strings.TrimPrefix(msgText, "/search ")))
				} else {
					cmds = append(cmds, func() tea.Msg {
						payload := map[string]string{"content": msgText, "ref_target_id": ""}
						data, _ := json.Marshal(payload)
						http.Post(apiUrl+"/api/chat", "application/json", bytes.NewBuffer(data))
						return fetchMessagesCmd()
					})
				}
			} else {
				// Handle Navigation
				if m.activeCat == nil {
					if len(m.catalogs) > 0 && m.cursor < len(m.catalogs) {
						cat := m.catalogs[m.cursor]
						m.activeCat = &cat
						m.bundleChain = nil
						m.cursor = 0
						cmds = append(cmds, fetchContentCmd(cat.ID, ""))
					}
				} else {
					// We are inside a catalog
					idx := m.cursor
					if idx == 0 {
						// Go back
						if len(m.bundleChain) > 0 {
							m.bundleChain = m.bundleChain[:len(m.bundleChain)-1]
							bID := ""
							if len(m.bundleChain) > 0 {
								bID = m.bundleChain[len(m.bundleChain)-1].ID
							}
							cmds = append(cmds, fetchContentCmd(m.activeCat.ID, bID))
						} else {
							m.activeCat = nil // Return to root catalogs
						}
						m.cursor = 0
					} else {
						idx-- // offset the ".."
						if idx < len(m.bundles) {
							// Dive into bundle
							b := m.bundles[idx]
							m.bundleChain = append(m.bundleChain, b)
							m.cursor = 0
							cmds = append(cmds, fetchContentCmd(m.activeCat.ID, b.ID))
						} else {
							// File selected, wait
							// We could trigger a download or show details. TUI file action.
							// For now, no-op or flash a message.
							fIdx := idx - len(m.bundles)
							if fIdx >= 0 && fIdx < len(m.files) {
								m.input.SetValue("/fetch " + m.files[fIdx].ID)
							}
						}
					}
				}
			}
		}
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case tickMsg:
		cmds = append(cmds, tickCmd(), func() tea.Msg { return fetchMessagesCmd() })
	case []Message:
		m.messages = msg
	case catalogsMsg:
		m.catalogs = msg
	case NodeTelemetry:
		m.telemetry = msg
	case statusBannerMsg:
		m.statusMsg = string(msg)
	case sseSub:
		m.sse = msg
		cmds = append(cmds, nextSSE(m.sse))
	case sseMsg:
		if msg.Event == "mesh_state" {
			var peers []Peer
			json.Unmarshal([]byte(msg.Data), &peers)
			m.meshPeers = peers
		} else if msg.Event == "cas_chunk_progress" {
			var dl ActiveDownload
			dlData := make(map[string]interface{})
			json.Unmarshal([]byte(msg.Data), &dlData)
			
			// We have to parse generic payload from the struct
			if idStr, ok := dlData["id"].(string); ok { dl.FileID = idStr }
			if idStr, ok := dlData["file_id"].(string); ok && dl.FileID == "" { dl.FileID = idStr }
			if name, ok := dlData["name"].(string); ok { dl.FileName = name }
			if name, ok := dlData["file_name"].(string); ok && dl.FileName == "" { dl.FileName = name }
			if tc, ok := dlData["total_chunks"].(float64); ok { dl.TotalChunks = int(tc) }
			if dc, ok := dlData["downloaded_chunks"].(float64); ok { dl.DownloadedChunks = int(dc) }
			if st, ok := dlData["status"].(string); ok { dl.Status = st }

			if m.downloads == nil {
				m.downloads = make(map[string]ActiveDownload)
			}
			
			// retain missing properties from map
			if exist, ok := m.downloads[dl.FileID]; ok {
				if dl.TotalChunks == 0 { dl.TotalChunks = exist.TotalChunks }
				if dl.FileName == "" { dl.FileName = exist.FileName }
			}
			m.downloads[dl.FileID] = dl
		} else if msg.Event == "chat_message" {
			var incoming Message
			if err := json.Unmarshal([]byte(msg.Data), &incoming); err == nil && incoming.RecipientID == "" {
				duplicate := false
				for _, existing := range m.messages {
					if incoming.ID != "" && existing.ID == incoming.ID {
						duplicate = true
						break
					}
				}
				if !duplicate {
					m.messages = append(m.messages, incoming)
				}
			}
		} else if msg.Event == "catalog_updated" {
			cmds = append(cmds, fetchCatalogsCmd)
		}
		cmds = append(cmds, nextSSE(m.sse))
	case contentMsg:
		m.bundles = msg.Bundles
		m.files = msg.Files
	case error:
		m.err = msg
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	cmds = append(cmds, cmd)

	return m, tea.Batch(cmds...)
}

func (m model) View() string {
	if m.width == 0 {
		return "Initializing Vault TUI..."
	}

	paneWidth := (m.width / 2) - 4
	if paneWidth < 24 {
		paneWidth = 24
	}
	paneHeight := m.height - 8
	if paneHeight < 8 {
		paneHeight = 8
	}

	// --- Left Pane: Explorer ---
	expTitle := "Root Catalogs"
	if m.activeCat != nil {
		expTitle = m.activeCat.Name
		for _, b := range m.bundleChain {
			expTitle += " / " + b.Name
		}
	}

	expContent := headerStyle.Render(expTitle) + "\n\n"

	if m.activeCat == nil {
		for i, c := range m.catalogs {
			cursor := "  "
			style := itemStyle
			if m.cursor == i {
				cursor = "> "
				style = selectedItemStyle
			}
			expContent += style.Render(fmt.Sprintf("%s[DB] %s", cursor, c.Name)) + "\n"
		}
		if len(m.catalogs) == 0 {
			expContent += systemStyle.Render("  No catalogs found.")
		}
	} else {
		// Navigation inside Catalog Context
		cursor := "  "
		style := itemStyle
		if m.cursor == 0 {
			cursor = "> "
			style = selectedItemStyle
		}
		expContent += style.Render(fmt.Sprintf("%s.. (Back)", cursor)) + "\n"

		for i, b := range m.bundles {
			idx := i + 1
			cursor = "  "
			style = itemStyle
			if m.cursor == idx {
				cursor = "> "
				style = selectedItemStyle
			}
			expContent += style.Render(fmt.Sprintf("%s[DIR] %s", cursor, b.Name)) + "\n"
		}

		for i, f := range m.files {
			idx := i + 1 + len(m.bundles)
			cursor = "  "
			style = systemStyle
			if m.cursor == idx {
				cursor = "> "
				style = selectedItemStyle
			}
			expContent += style.Render(fmt.Sprintf("%s- %s", cursor, f.Path)) + "\n"
		}
	}

	leftPane := leftPaneStyle.Width(paneWidth).Height(paneHeight).Render(expContent)

	// --- Right Pane: Dynamic Content ---
	var rightPaneContent string

	tabs := []string{"[0] COMMS", "[1] MESH", "[2] SWARM", "[3] NODE"}
	var renderedTabs []string
	for i, t := range tabs {
		if m.tabIndex == i {
			renderedTabs = append(renderedTabs, activeTabStyle.Render(t))
		} else {
			renderedTabs = append(renderedTabs, inactiveTabStyle.Render(t))
		}
	}
	navBar := lipgloss.JoinHorizontal(lipgloss.Top, renderedTabs...) + "\n\n"
	
	switch m.tabIndex {
	case 0:
		chatContent := navBar
		if m.err != nil {
			chatContent += lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Render(fmt.Sprintf("Mesh Error: %v", m.err)) + "\n\n"
		}
		
		visibleMsgs := m.messages
		maxRows := paneHeight - 6
		if maxRows < 1 {
			maxRows = 1
		}
		if len(visibleMsgs) > maxRows {
			visibleMsgs = visibleMsgs[len(visibleMsgs)-maxRows:]
		}
	
		for _, msg := range visibleMsgs {
			t := time.Unix(msg.Time, 0).Format("15:04")
			author := msg.AuthorID
			if len(author) > 8 {
				author = author[:8] + "..."
			}
			chatContent += fmt.Sprintf("[%s] %s %s\n",
				systemStyle.Render(t),
				msgAuthorStyle.Render(author+":"),
				msgTextStyle.Render(msg.Content),
			)
		}
		rightPaneContent = chatContent
	case 1:
		meshContent := navBar
		meshContent += fmt.Sprintf(itemStyle.Render("Active Nodes: %d")+"\n\n", len(m.meshPeers))
		for _, p := range m.meshPeers {
			display := p.ID
			if len(display) > 12 {
				display = display[:6] + "..." + display[len(display)-4:]
			}
			if p.Name != "" {
				display = fmt.Sprintf("%s (%s)", p.Name, display)
			}
			
			meshContent += fmt.Sprintf("%s %s %s\n", 
				msgAuthorStyle.Render(display),
				systemStyle.Render(fmt.Sprintf("(%s, %s)", p.Status, p.Latency)),
				systemStyle.Render(p.Route),
			)
		}
		rightPaneContent = meshContent
	case 2:
		swarmContent := navBar
		dlKeys := make([]string, 0, len(m.downloads))
		for k := range m.downloads {
			dlKeys = append(dlKeys, k)
		}
		sort.Strings(dlKeys)
		for _, k := range dlKeys {
			v := m.downloads[k]
			percent := 0.0
			if v.TotalChunks > 0 {
				percent = float64(v.DownloadedChunks) / float64(v.TotalChunks) * 100.0
			}
			
			statusColor := systemStyle
			if v.Status == "completed" {
				statusColor = successStyle
			} else if v.Status == "failed" {
				statusColor = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
			}
			
			swarmContent += fmt.Sprintf("%s\n%s  %.1f%% (%d / %d chunks)\n\n", 
				msgAuthorStyle.Render(v.FileName),
				statusColor.Render(fmt.Sprintf("[%s]", v.Status)),
				percent, v.DownloadedChunks, v.TotalChunks,
			)
		}
		if len(m.downloads) == 0 {
			swarmContent += systemStyle.Render("No active CAS chunk ingestions.")
		}
		rightPaneContent = swarmContent
	case 3:
		t := m.telemetry
		nodeContent := navBar
		name := t.NodeName
		if name == "" {
			name = "(unnamed)"
		}
		nodeContent += fmt.Sprintf("%s %s\n", msgAuthorStyle.Render("Node Name:"), itemStyle.Render(name))
		nodeContent += fmt.Sprintf("%s %s\n", msgAuthorStyle.Render("Peer ID:  "), itemStyle.Render(t.NodeID))
		if t.DialAddr != "" {
			nodeContent += fmt.Sprintf("%s %s\n", msgAuthorStyle.Render("Dial Addr:"), itemStyle.Render(t.DialAddr))
		}
		nodeContent += "\n"
		nodeContent += fmt.Sprintf("%s %s / %d GB (%d chunks)\n", msgAuthorStyle.Render("CAS Usage:"), successStyle.Render(formatBytes(float64(t.CASBytes))), t.CASLimitGB, t.CASChunks)
		nodeContent += fmt.Sprintf("%s %d catalogs, %d files\n", msgAuthorStyle.Render("Vault DB: "), t.CatalogCount, t.FileCount)
		nodeContent += fmt.Sprintf("%s %d active / %d known\n", msgAuthorStyle.Render("Mesh Net: "), t.ActivePeers, t.PeerCount)
		nodeContent += fmt.Sprintf("%s %ds\n", msgAuthorStyle.Render("Uptime:   "), t.UptimeSecs)
		rightPaneContent = nodeContent
	}
	
	rightPane := rightPaneStyle.Width(paneWidth).Height(paneHeight).Render(rightPaneContent)

	// Join panes
	layout := lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)

	// Bottom Output
	banner := ""
	if m.statusMsg != "" {
		banner = "\n" + successStyle.Render(">> "+m.statusMsg)
	}
	footer := banner + "\n" + m.input.View() + "\n\n" + systemStyle.Render("Chat or /dial <addr> /search <q> /import <url> · Tab: Switch · Up/Down/Enter: Browse · Ctrl+C: Quit")

	return lipgloss.NewStyle().Padding(1, 2).Render(layout + footer)
}
