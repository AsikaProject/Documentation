package main

import (
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/gomarkdown/markdown"
	"github.com/gomarkdown/markdown/html"
	"github.com/gomarkdown/markdown/parser"
)

type DocPage struct {
	Path    string
	Title   string
	Content template.HTML
}

type SearchResult struct {
	Path      string
	Title     string
	MatchLine string
	Score     int
}

type DocIndex struct {
	mu     sync.RWMutex
	pages  []DocPage
	index  map[string][]int
	titles map[string]string
}

var idx = &DocIndex{
	index:  make(map[string][]int),
	titles: make(map[string]string),
}

func loadDocs(docDir string) error {
	entries, err := os.ReadDir(docDir)
	if err != nil {
		return err
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}

		data, err := os.ReadFile(filepath.Join(docDir, e.Name()))
		if err != nil {
			log.Printf("skip %s: %v", e.Name(), err)
			continue
		}

		title := extractTitle(string(data), e.Name())
		content := renderMarkdown(data)

		page := DocPage{
			Path:    e.Name(),
			Title:   title,
			Content: template.HTML(content),
		}

		idx.mu.Lock()
		pIdx := len(idx.pages)
		idx.pages = append(idx.pages, page)
		idx.titles[e.Name()] = title
		indexText := title + " " + string(data)
		words := tokenize(indexText)
		for _, w := range words {
			idx.index[w] = append(idx.index[w], pIdx)
		}
		idx.mu.Unlock()

		log.Printf("loaded: %s (%d bytes)", e.Name(), len(data))
	}

	return nil
}

func extractTitle(data, filename string) string {
	lines := strings.SplitN(data, "\n", 10)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			return strings.TrimPrefix(trimmed, "# ")
		}
	}
	name := strings.TrimSuffix(filename, ".md")
	name = strings.ReplaceAll(name, "-", " ")
	name = strings.ReplaceAll(name, "_", " ")
	if idx := strings.Index(name, " "); idx > 0 {
		name = name[idx+1:]
	}
	return name
}

func renderMarkdown(data []byte) []byte {
	ext := parser.CommonExtensions | parser.AutoHeadingIDs | parser.FencedCode
	p := parser.NewWithExtensions(ext)

	opts := html.RendererOptions{
		Flags: html.CommonFlags | html.HrefTargetBlank,
	}
	renderer := html.NewRenderer(opts)

	return markdown.Render(p.Parse(data), renderer)
}

func tokenize(text string) []string {
	text = strings.ToLower(text)
	replacer := strings.NewReplacer(
		"-", " ", "_", " ", "/", " ", "(", " ", ")", " ",
		"[", " ", "]", " ", "{", " ", "}", " ", ":", " ",
		".", " ", ",", " ", "#", " ", ">", " ", "<", " ",
		"=", " ", "!", " ", "?", " ", "\"", " ", "'", " ",
		"`", " ", "|", " ", "\\", " ", "\n", " ", "\r", " ",
		"\t", " ",
	)
	text = replacer.Replace(text)

	words := strings.Fields(text)
	seen := make(map[string]bool)
	var unique []string
	for _, w := range words {
		if len(w) < 2 || seen[w] {
			continue
		}
		seen[w] = true
		unique = append(unique, w)
	}
	return unique
}

func searchDocs(query string) []SearchResult {
	if query == "" {
		return nil
	}

	query = strings.ToLower(strings.TrimSpace(query))
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return nil
	}

	idx.mu.RLock()
	defer idx.mu.RUnlock()

	pageScores := make(map[int]int)
	pageTerms := make(map[int]map[string]bool)

	for _, term := range terms {
		if indices, ok := idx.index[term]; ok {
			for _, pIdx := range indices {
				pageScores[pIdx]++
				if pageTerms[pIdx] == nil {
					pageTerms[pIdx] = make(map[string]bool)
				}
				pageTerms[pIdx][term] = true
			}
		}
	}

	if len(pageScores) == 0 {
		for i, p := range idx.pages {
			content := strings.ToLower(string(p.Content))
			if strings.Contains(content, query) {
				pageScores[i] = 1
				if pageTerms[i] == nil {
					pageTerms[i] = make(map[string]bool)
				}
				pageTerms[i][query] = true
			}
		}
	}

	type scored struct {
		pIdx  int
		score int
	}

	var scoredPages []scored
	for pIdx, score := range pageScores {
		scoredPages = append(scoredPages, scored{pIdx, score})
	}
	sort.Slice(scoredPages, func(i, j int) bool {
		if scoredPages[i].score != scoredPages[j].score {
			return scoredPages[i].score > scoredPages[j].score
		}
		return idx.pages[scoredPages[i].pIdx].Title < idx.pages[scoredPages[j].pIdx].Title
	})

	var results []SearchResult
	for _, sp := range scoredPages {
		page := idx.pages[sp.pIdx]
		matchLine := findMatchLine(string(page.Content), terms, pageTerms[sp.pIdx])
		results = append(results, SearchResult{
			Path:      page.Path,
			Title:     page.Title,
			MatchLine: matchLine,
			Score:     sp.score,
		})
	}

	return results
}

func findMatchLine(content string, terms []string, matchedTerms map[string]bool) string {
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		plain := stripHTML(line)
		lower := strings.ToLower(plain)
		for _, term := range terms {
			if strings.Contains(lower, term) {
				text := strings.TrimSpace(plain)
				if len(text) > 120 {
					text = text[:120] + "..."
				}
				return text
			}
		}
	}
	if matchedTerms != nil {
		for t := range matchedTerms {
			for _, line := range lines {
				if strings.Contains(strings.ToLower(line), t) {
					text := strings.TrimSpace(stripHTML(line))
					if len(text) > 120 {
						text = text[:120] + "..."
					}
					return text
				}
			}
		}
	}
	return ""
}

func stripHTML(s string) string {
	var result strings.Builder
	inTag := false
	for _, r := range s {
		if r == '<' {
			inTag = true
			continue
		}
		if r == '>' {
			inTag = false
			continue
		}
		if !inTag {
			result.WriteRune(r)
		}
	}
	return result.String()
}

func main() {
	exe, _ := os.Executable()
	base := filepath.Dir(exe)
	docDir := filepath.Join(base, "doc")

	if info, err := os.Stat(docDir); err != nil || !info.IsDir() {
		if cwd, err := os.Getwd(); err == nil {
			docDir = filepath.Join(cwd, "doc")
		}
	}

	if info, err := os.Stat(docDir); err != nil || !info.IsDir() {
		log.Fatalf("doc directory not found at %s", docDir)
	}

	if err := loadDocs(docDir); err != nil {
		log.Fatalf("failed to load docs: %v", err)
	}

	r := gin.Default()

	r.SetHTMLTemplate(buildTemplate())

	r.GET("/", func(c *gin.Context) {
		idx.mu.RLock()
		pages := make([]DocPage, len(idx.pages))
		copy(pages, idx.pages)
		idx.mu.RUnlock()

		c.HTML(http.StatusOK, "index.html", gin.H{
			"pages": pages,
			"query": "",
		})
	})

	r.GET("/view/:name", func(c *gin.Context) {
		name := c.Param("name")
		if !strings.HasSuffix(name, ".md") {
			name += ".md"
		}

		name = filepath.Base(name)

		idx.mu.RLock()
		var page *DocPage
		for i := range idx.pages {
			if idx.pages[i].Path == name {
				page = &idx.pages[i]
				break
			}
		}
		idx.mu.RUnlock()

		if page == nil {
			c.HTML(http.StatusNotFound, "index.html", gin.H{
				"error": "Document not found",
				"pages": idx.pages,
				"query": "",
			})
			return
		}

		c.HTML(http.StatusOK, "view.html", gin.H{
			"title":   page.Title,
			"content": page.Content,
			"path":    page.Path,
		})
	})

	r.GET("/search", func(c *gin.Context) {
		q := c.Query("q")
		results := searchDocs(q)

		idx.mu.RLock()
		pages := make([]DocPage, len(idx.pages))
		copy(pages, idx.pages)
		idx.mu.RUnlock()

		c.HTML(http.StatusOK, "index.html", gin.H{
			"pages":   pages,
			"results": results,
			"query":   q,
		})
	})

	port := os.Getenv("DOC_PORT")
	if port == "" {
		port = "9090"
	}

	log.Printf("doc server starting on http://localhost:%s", port)
	log.Printf("loaded %d documents from %s", len(idx.pages), docDir)

	if err := r.Run(":" + port); err != nil {
		log.Fatal(err)
	}
}

func buildTemplate() *template.Template {
	funcMap := template.FuncMap{
		"contains": strings.Contains,
		"lower":    strings.ToLower,
		"add": func(a, b int) int {
			return a + b
		},
	}

	tpl := template.New("").Funcs(funcMap)

	template.Must(tpl.Parse(fsTemplate))

	return tpl
}

var fsTemplate = `{{define "index.html"}}
<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>Asika 文档服务器</title>
<style>
  :root {
    --bg: #f8f9fa;
    --card: #fff;
    --text: #1a1a2e;
    --primary: #4361ee;
    --primary-hover: #3a56d4;
    --accent: #e94560;
    --border: #e0e0e0;
    --muted: #6c757d;
    --shadow: 0 2px 12px rgba(0,0,0,0.08);
  }
  * { margin:0; padding:0; box-sizing:border-box; }
  body {
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Noto Sans SC", sans-serif;
    background: var(--bg);
    color: var(--text);
    line-height: 1.6;
    min-height: 100vh;
  }
  .header {
    background: linear-gradient(135deg, #4361ee, #7209b7);
    color: #fff;
    padding: 2rem 1.5rem;
    text-align: center;
  }
  .header h1 { font-size: 2rem; margin-bottom: 0.3rem; font-weight: 700; }
  .header p { opacity: 0.85; font-size: 0.95rem; }
  .search-box {
    max-width: 700px;
    margin: 1.2rem auto 0;
    display: flex;
    gap: 0;
  }
  .search-box input {
    flex: 1;
    padding: 0.8rem 1.2rem;
    border: none;
    border-radius: 8px 0 0 8px;
    font-size: 1rem;
    outline: none;
  }
  .search-box button {
    padding: 0.8rem 1.8rem;
    background: var(--accent);
    color: #fff;
    border: none;
    border-radius: 0 8px 8px 0;
    font-size: 1rem;
    cursor: pointer;
    font-weight: 600;
    transition: background 0.2s;
  }
  .search-box button:hover { background: #d63852; }
  .container { max-width: 1100px; margin: 0 auto; padding: 2rem 1.5rem; }
  .results-header { margin-bottom: 1.5rem; }
  .results-header h2 { font-size: 1.2rem; color: var(--muted); }
  .results-header em { color: var(--primary); font-style: normal; font-weight: 700; }
  .result-item {
    background: var(--card);
    border-radius: 10px;
    padding: 1.2rem 1.5rem;
    margin-bottom: 1rem;
    box-shadow: var(--shadow);
    transition: transform 0.15s;
  }
  .result-item:hover { transform: translateY(-2px); }
  .result-item h3 { margin-bottom: 0.3rem; }
  .result-item h3 a {
    color: var(--primary);
    text-decoration: none;
    font-size: 1.1rem;
  }
  .result-item h3 a:hover { text-decoration: underline; }
  .result-item .path {
    font-size: 0.8rem;
    color: var(--muted);
    margin-bottom: 0.5rem;
  }
  .result-item .match {
    font-size: 0.9rem;
    color: #555;
    background: #f0f2ff;
    padding: 0.4rem 0.7rem;
    border-radius: 4px;
    display: inline-block;
  }
  .result-item .score {
    font-size: 0.75rem;
    color: var(--muted);
    float: right;
  }
  .doc-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
    gap: 1rem;
    margin-top: 1.5rem;
  }
  .doc-card {
    background: var(--card);
    border-radius: 10px;
    padding: 1.2rem 1.5rem;
    box-shadow: var(--shadow);
    transition: transform 0.15s, box-shadow 0.15s;
    border-left: 4px solid var(--primary);
    display: flex;
    flex-direction: column;
  }
  .doc-card:hover {
    transform: translateY(-3px);
    box-shadow: 0 4px 20px rgba(0,0,0,0.12);
  }
  .doc-card .num {
    font-size: 0.75rem;
    color: var(--muted);
    margin-bottom: 0.3rem;
  }
  .doc-card h3 { font-size: 1rem; margin-bottom: 0.5rem; flex: 1; }
  .doc-card h3 a {
    color: var(--text);
    text-decoration: none;
  }
  .doc-card h3 a:hover { color: var(--primary); }
  .doc-card .desc {
    font-size: 0.85rem;
    color: var(--muted);
    line-height: 1.4;
  }
  .categories { margin-bottom: 2rem; }
  .categories h2 {
    font-size: 1.1rem;
    color: var(--muted);
    margin-bottom: 0.8rem;
    padding-bottom: 0.5rem;
    border-bottom: 2px solid var(--border);
  }
  .footer {
    text-align: center;
    padding: 2rem;
    color: var(--muted);
    font-size: 0.85rem;
  }
  @media (max-width: 600px) {
    .header h1 { font-size: 1.5rem; }
    .doc-grid { grid-template-columns: 1fr; }
    .search-box { flex-direction: column; }
    .search-box input { border-radius: 8px; }
    .search-box button { border-radius: 8px; margin-top: 0.5rem; }
  }
</style>
</head>
<body>
<div class="header">
  <h1>Asika 文档服务器</h1>
  <p>Asika 项目完整文档 — 架构 / API / 配置 / 开发指南</p>
  <form class="search-box" action="/search" method="GET">
    <input type="text" name="q" placeholder="搜索文档关键词..." value="{{.query}}" autofocus>
    <button type="submit">搜索</button>
  </form>
</div>

<div class="container">
  {{if .results}}
  <div class="results-header">
    <h2>找到 <em>{{len .results}}</em> 个结果 "<em>{{.query}}</em>"</h2>
  </div>
  {{range .results}}
  <div class="result-item">
    <div class="score">匹配度: {{.Score}}</div>
    <h3><a href="/view/{{.Path}}">{{.Title}}</a></h3>
    <div class="path">{{.Path}}</div>
    {{if .MatchLine}}<div class="match">{{.MatchLine}}</div>{{end}}
  </div>
  {{end}}
  {{end}}

  {{if .error}}
  <div class="results-header"><h2 style="color:var(--accent)">{{.error}}</h2></div>
  {{end}}

  <div class="categories">
    <h2>所有文档 ({{len .pages}} 篇)</h2>
  </div>

  <div class="doc-grid">
    {{range $i, $p := .pages}}
    <div class="doc-card">
      <div class="num">{{add $i 1}}</div>
      <h3><a href="/view/{{$p.Path}}">{{$p.Title}}</a></h3>
      <div class="desc">{{$p.Path}}</div>
    </div>
    {{end}}
  </div>
</div>

<div class="footer">
  Asika 文档服务器 — 基于 Gin + gomarkdown 构建
</div>
</body>
</html>
{{end}}

{{define "view.html"}}
<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>{{.title}} — Asika 文档</title>
<style>
  :root {
    --bg: #f8f9fa;
    --card: #fff;
    --text: #1a1a2e;
    --primary: #4361ee;
    --border: #e0e0e0;
    --muted: #6c757d;
    --code-bg: #f4f4f8;
  }
  * { margin:0; padding:0; box-sizing:border-box; }
  body {
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Noto Sans SC", sans-serif;
    background: var(--bg);
    color: var(--text);
    line-height: 1.7;
  }
  .nav-bar {
    background: var(--card);
    border-bottom: 1px solid var(--border);
    padding: 0.8rem 1.5rem;
    display: flex;
    align-items: center;
    gap: 1rem;
    position: sticky;
    top: 0;
    z-index: 100;
    backdrop-filter: blur(6px);
  }
  .nav-bar a {
    color: var(--primary);
    text-decoration: none;
    font-weight: 600;
    font-size: 0.95rem;
  }
  .nav-bar a:hover { text-decoration: underline; }
  .nav-bar .title { font-size: 0.85rem; color: var(--muted); flex: 1; text-align: right; }
  .container {
    max-width: 900px;
    margin: 0 auto;
    padding: 2rem 1.5rem 4rem;
  }
  .content {
    background: var(--card);
    padding: 2.5rem;
    border-radius: 12px;
    box-shadow: 0 1px 8px rgba(0,0,0,0.06);
  }
  .content h1 { font-size: 2rem; margin-bottom: 1rem; color: var(--text); border-bottom: 2px solid var(--primary); padding-bottom: 0.5rem; }
  .content h2 { font-size: 1.4rem; margin: 1.8rem 0 0.8rem; color: #333; }
  .content h3 { font-size: 1.15rem; margin: 1.5rem 0 0.6rem; color: #444; }
  .content h4 { font-size: 1rem; margin: 1.2rem 0 0.5rem; color: #555; }
  .content p { margin-bottom: 0.8rem; }
  .content ul, .content ol { margin: 0.5rem 0 0.8rem 1.5rem; }
  .content li { margin-bottom: 0.3rem; }
  .content code {
    background: var(--code-bg);
    padding: 0.15rem 0.4rem;
    border-radius: 3px;
    font-size: 0.88em;
    font-family: "Fira Code", "Cascadia Code", monospace;
  }
  .content pre {
    background: #1e1e2e;
    color: #cdd6f4;
    padding: 1rem 1.2rem;
    border-radius: 8px;
    overflow-x: auto;
    margin: 0.8rem 0;
    font-size: 0.88rem;
    line-height: 1.5;
  }
  .content pre code { background: none; padding: 0; color: inherit; }
  .content table {
    width: 100%;
    border-collapse: collapse;
    margin: 1rem 0;
    font-size: 0.9rem;
  }
  .content th, .content td {
    border: 1px solid var(--border);
    padding: 0.5rem 0.8rem;
    text-align: left;
  }
  .content th { background: #f0f2ff; font-weight: 600; }
  .content tr:nth-child(even) { background: #fafbfc; }
  .content blockquote {
    border-left: 4px solid var(--primary);
    padding: 0.5rem 1rem;
    margin: 1rem 0;
    background: #f0f2ff;
    border-radius: 0 6px 6px 0;
    color: #555;
  }
  .content img { max-width: 100%; border-radius: 6px; margin: 1rem 0; }
  .content a { color: var(--primary); }
  .content hr { margin: 2rem 0; border: none; border-top: 1px solid var(--border); }
  @media (max-width: 600px) {
    .container { padding: 1rem; }
    .content { padding: 1.2rem; }
    .content h1 { font-size: 1.4rem; }
  }
</style>
</head>
<body>
<div class="nav-bar">
  <a href="/">← 返回首页</a>
  <span class="title">{{.title}}</span>
  <span style="font-size:0.75rem;color:var(--muted);">{{.path}}</span>
</div>
<div class="container">
  <div class="content">{{.content}}</div>
</div>
</body>
</html>
{{end}}`
