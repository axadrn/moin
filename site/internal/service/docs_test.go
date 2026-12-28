package service

import (
	"sync"
	"testing"
	"testing/fstest"
)

func TestDocsGroupsConcurrent(t *testing.T) {
	files := fstest.MapFS{
		"docs/getting-started.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Get started\ngroup: Docs\norder: 1\n---\n\nHello.\n"),
		},
		"docs/extra.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Extra\norder: 2\n---\n\nMore.\n"),
		},
		"docs/guides/deploy-nextjs.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Next.js\ngroup: Guides\norder: 1\n---\n\nIgnored.\n"),
		},
	}

	for _, live := range []bool{false, true} {
		docs := NewDocs(files, live)
		var wg sync.WaitGroup
		errs := make(chan error, 16)
		for range 16 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				groups, err := docs.Groups()
				if err != nil {
					errs <- err
					return
				}
				if len(groups) != 2 || groups[0].Title != "Docs" || groups[1].Title != "More" {
					errs <- errUnexpectedGroups
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("live=%v: %v", live, err)
		}
		if live && docs.groups != nil {
			t.Fatalf("live=true mutated cached groups")
		}
		if !live && docs.groups == nil {
			t.Fatalf("live=false did not cache groups")
		}
	}
}

type docsTestError string

func (e docsTestError) Error() string { return string(e) }

const errUnexpectedGroups = docsTestError("unexpected group count")
