package main

import (
	"context"
	"errors"
	"foldarc/src/phonetic"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The search worker owns all filesystem handles. A UI request can replace
// the worker's query without joining a slow disk operation or sharing a book.
const (
	searchLimit      = 10000
	searchPathBudget = 8 << 20
	searchTextLimit  = 4 << 20
	searchQueueLimit = 32768
)

type fileMatch struct {
	path     string
	dir      bool
	size     int64
	modified time.Time
}

type searchBatch struct {
	hits                 []fileMatch
	seen, skipped, large int
	done, limited        bool
}

func scanFiles(ctx context.Context, roots []string, deep bool, q *searchPlan, emit func(searchBatch) bool) {
	scanFilesBounded(ctx, roots, deep, q, emit, searchQueueLimit)
}

func scanFilesBounded(ctx context.Context, roots []string, deep bool, q *searchPlan, emit func(searchBatch) bool, capacity int) {
	scanWithWorkers(ctx, roots, deep, q, emit, capacity, 1)
}

type pendingDir struct{ dir, root string }

// Keep a single bounded frontier and a single publication stream. Workers
// only contend for directories, never individual files or UI state.
type searchFrontier struct {
	sync.Mutex
	ready                         *sync.Cond
	queue                         []pendingDir
	head, bytes, active, capacity int
	closed                        bool
	quietUntil                    time.Time
}

func (f *searchFrontier) push(d pendingDir) bool {
	f.Lock()
	defer f.Unlock()
	if len(f.queue)-f.head >= f.capacity || f.bytes+len(d.dir) > searchPathBudget {
		return false
	}
	if len(f.queue) == cap(f.queue) && f.head > len(f.queue)/4 {
		n := copy(f.queue, f.queue[f.head:])
		clear(f.queue[n:])
		f.queue, f.head = f.queue[:n], 0
	}
	f.queue = append(f.queue, d)
	f.bytes += len(d.dir)
	f.ready.Signal()
	return true
}

func (f *searchFrontier) take(finished bool) (pendingDir, bool) {
	f.Lock()
	defer f.Unlock()
	if finished {
		f.active--
	}
	for !f.closed && f.active != 0 && (f.head == len(f.queue) || !f.quietUntil.IsZero() && time.Now().Before(f.quietUntil)) {
		f.ready.Wait()
	}
	if f.closed || f.head == len(f.queue) {
		f.ready.Broadcast()
		return pendingDir{}, false
	}
	if !f.quietUntil.IsZero() && !time.Now().Before(f.quietUntil) {
		f.quietUntil = time.Time{}
		f.ready.Signal()
	}
	d := f.queue[f.head]
	f.queue[f.head] = pendingDir{}
	f.head++
	f.active++
	f.bytes -= len(d.dir)
	return d, true
}

func scanWithWorkers(ctx context.Context, roots []string, deep bool, q *searchPlan, emit func(searchBatch) bool, capacity, workers int) {
	if ctx.Err() != nil {
		return
	}
	if q.invalid || len(q.terms)+len(q.content) == 0 {
		emit(searchBatch{done: true})
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f := searchFrontier{capacity: capacity}
	f.ready = sync.NewCond(&f.Mutex)
	for _, root := range roots {
		if root != "" {
			f.queue = append(f.queue, pendingDir{root, root})
			f.bytes += len(root)
		}
	}
	// If the window takes too long to accept an update, let one reader
	// retire at the next directory boundary for a second.
	publish := func(b searchBatch) bool {
		start := time.Now()
		ok := emit(b)
		if ok && workers > 1 && time.Since(start) > 35*time.Millisecond {
			f.Lock()
			f.quietUntil = time.Now().Add(time.Second)
			f.Unlock()
		}
		return ok
	}
	var mu sync.Mutex
	var total searchBatch
	count, used := 0, 0
	next := time.Now().Add(70 * time.Millisecond)
	merge := func(batch searchBatch) bool {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil {
			return false
		}
		total.seen += batch.seen
		total.skipped += batch.skipped
		total.large += batch.large
		for _, h := range batch.hits {
			if count >= searchLimit || used+len(h.path) > searchPathBudget {
				total.limited = true
				total.done = true
				emit(total)
				cancel()
				return false
			}
			total.hits = append(total.hits, h)
			used += len(h.path)
			count++
			if len(total.hits) == 128 {
				if !publish(total) {
					cancel()
					return false
				}
				total.hits = nil
				next = time.Now().Add(120 * time.Millisecond)
			}
		}
		if time.Now().After(next) && ctx.Err() == nil {
			if !publish(total) {
				cancel()
				return false
			}
			total.hits = nil
			next = time.Now().Add(120 * time.Millisecond)
		}
		return ctx.Err() == nil
	}
	stop := context.AfterFunc(ctx, func() { f.Lock(); f.closed = true; f.ready.Broadcast(); f.Unlock() })
	defer stop()
	worker := func() {
		defer beginSearchThread()()
		plan := *q
		plan.sounds = phonetic.Scratch{}
		walkSearch(ctx, &f, deep, &plan, merge)
	}
	var wg sync.WaitGroup
	for i := 1; i < min(workers, 2); i++ {
		wg.Add(1)
		go func() { defer wg.Done(); worker() }()
	}
	worker()
	wg.Wait()
	if ctx.Err() == nil {
		total.done = true
		emit(total)
	}
}

func walkSearch(ctx context.Context, f *searchFrontier, deep bool, q *searchPlan, send func(searchBatch) bool) {
	var batch searchBatch
	next := time.Now().Add(70 * time.Millisecond)
	flush := func() bool {
		ok := send(batch)
		batch = searchBatch{}
		next = time.Now().Add(120 * time.Millisecond)
		return ok
	}
	var buf []byte
	// Keep the shallow breadth-first pass. When the frontier fills, descend
	// immediately, then resume the parent iterator. Never drop a subtree.
	var visit func(pendingDir, int) bool
	visit = func(current pendingDir, depth int) bool {
		if ctx.Err() != nil {
			return false
		}
		if depth >= 256 {
			batch.skipped++
			return true
		}
		// Also check when dequeued. A directory may have been replaced
		// since we saw it in its parent.
		info, err := os.Lstat(current.dir)
		if err != nil || !info.IsDir() || skipSearchLink(info) {
			batch.skipped++
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		folder, err := os.Open(current.dir)
		if err != nil {
			batch.skipped++
			return true
		}
		defer folder.Close()
		for {
			if ctx.Err() != nil {
				return false
			}
			entries, err := folder.ReadDir(128)
			for _, entry := range entries {
				if ctx.Err() != nil {
					return false
				}
				if len(batch.hits) >= 128 || (batch.seen&31 == 0 || len(batch.hits) != 0) && time.Now().After(next) {
					if !flush() {
						return false
					}
				}
				batch.seen++
				name := entry.Name()
				stat, e := entry.Info()
				if e != nil {
					batch.skipped++
					continue
				}
				dir := stat.IsDir()
				if skipSearchLink(stat) || !dir && !stat.Mode().IsRegular() {
					continue
				}
				if dir && deep {
					child := filepath.Join(current.dir, name)
					if !f.push(pendingDir{child, current.root}) && !visit(pendingDir{child, current.root}, depth+1) {
						return false
					}
				}
				var path string
				if q.path {
					path = filepath.Join(current.dir, name)
					if q.relativeGlob {
						path = strings.TrimLeft(strings.TrimPrefix(path, current.root), string(filepath.Separator))
					}
					path = filepath.ToSlash(path)
				}
				if !q.candidate(name, path, "", dir, stat.Size(), stat.ModTime()) {
					continue
				}
				full := filepath.Join(current.dir, name)
				if len(q.content) != 0 {
					if !plainSearchFile(name) {
						continue
					}
					if stat.Size() > searchTextLimit {
						batch.large++
						continue
					}
					ok, e := q.matchContent(ctx, full, stat, &buf)
					if e != nil {
						batch.skipped++
						continue
					}
					if !ok {
						continue
					}
				}
				batch.hits = append(batch.hits, fileMatch{full, dir, stat.Size(), stat.ModTime()})
			}
			if err != nil {
				if err != io.EOF {
					batch.skipped++
				}
				break
			}
		}
		return true
	}
	for done := false; ctx.Err() == nil; done = true {
		current, ok := f.take(done)
		if !ok {
			break
		}
		if !visit(current, 0) {
			return
		}
	}
	if ctx.Err() == nil {
		flush()
	}
}

func plainSearchFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case "", ".txt", ".text", ".md", ".markdown", ".rst", ".log", ".csv", ".tsv", ".json", ".jsonl", ".xml", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".sql", ".srt", ".vtt", ".html", ".htm", ".css", ".js", ".jsx", ".ts", ".tsx", ".vue", ".py", ".go", ".rs", ".c", ".cpp", ".cc", ".h", ".hpp", ".java", ".kt", ".cs", ".swift", ".rb", ".php", ".lua", ".r", ".m", ".tex", ".bib", ".sh", ".ps1", ".bat", ".cmd", ".gitignore", ".env":
		return true
	}
	return false
}

func (q *searchPlan) matchContent(ctx context.Context, path string, info os.FileInfo, buf *[]byte) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !actual.Mode().IsRegular() || actual.Size() < 0 || actual.Size() > searchTextLimit || !os.SameFile(info, actual) {
		return false, errors.New("文件已更改")
	}
	n := int(actual.Size())
	if cap(*buf) < n {
		*buf = make([]byte, n)
	}
	raw := (*buf)[:n]
	for pos := 0; pos < n; {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		end := min(pos+(64<<10), n)
		if _, err = io.ReadFull(f, raw[pos:end]); err != nil {
			return false, err
		}
		pos = end
	}
	value, ok := decodeText(raw)
	if !ok || strings.ContainsRune(value, 0) {
		return false, nil
	}
	for _, term := range q.content {
		if term.text.matches(value) == term.exclude {
			return false, nil
		}
	}
	return true, nil
}
