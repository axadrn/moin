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
		"docs/basics/from-zero-to-live.md": &fstest.MapFile{
			Data: []byte("---\ntitle: From zero to live\ngroup: Basics\norder: 1\n---\n\nStep 1.\n"),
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
				if len(groups) != 2 {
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
