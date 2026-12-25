package provision

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/specfiles"
)

var errFrontMatter = &knowledge.InvalidError{Err: errors.New("the front matter is not valid YAML with kind, title and services")}

func (p *Provisioner) provisionKnowledge(ctx context.Context, present map[string]bool) (bool, error) {
	files, err := specfiles.ScanMarkdown(p.dir, p.skipped()...)
	if err != nil {
		return false, errors.Join(ErrDirUnreadable, err)
	}
	loaded := make(map[string]bool, len(files))
	failing := false
	for _, f := range files {
		entry, found, err := p.readKnowledge(f.Path)
		if err == nil && !found {
			continue
		}
		present[f.Path], loaded[f.Path] = true, true
		if err == nil {
			err = p.saveKnowledge(ctx, f.Path, entry)
		}
		if err == nil {
			err = p.store.clearError(ctx, f.Path)
			delete(p.logged, f.Path)
			if err != nil {
				return failing, err
			}
			continue
		}
		if failing, err = p.fail(ctx, f, false, err); err != nil {
			return failing, err
		}
	}
	return failing, p.noteKnowledgeGone(ctx, loaded)
}

func (p *Provisioner) readKnowledge(file string) (knowledge.Input, bool, error) {
	raw, err := specfiles.Read(p.dir, file)
	if err != nil {
		return knowledge.Input{}, false, err
	}
	return parseKnowledge(file, string(raw))
}

func (p *Provisioner) saveKnowledge(ctx context.Context, file string, entry knowledge.Input) error {
	id, saved, err := p.knowledge.SaveFile(ctx, Principal, file, entry)
	if err == nil && saved {
		p.saves++
		p.logger.InfoContext(ctx, "provisioned a knowledge entry", slog.String("path", file), slog.String("knowledge_id", id))
	}
	return err
}

func (p *Provisioner) noteKnowledgeGone(ctx context.Context, loaded map[string]bool) error {
	entries, err := p.knowledge.Files(ctx)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if loaded[e.Path] || e.Gone {
			continue
		}
		if err := p.knowledge.FileGone(ctx, Principal, e.ID); err != nil {
			return err
		}
		p.logger.InfoContext(ctx, "a provisioned file is gone; its knowledge entry stays, and runs no longer start with it", slog.String("path", e.Path), slog.String("knowledge_id", e.ID))
	}
	return nil
}

func parseKnowledge(file, text string) (knowledge.Input, bool, error) {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	rest, found := strings.CutPrefix(text, "---\n")
	if !found {
		return knowledge.Input{}, false, nil
	}
	head, body, found := strings.Cut(rest+"\n", "\n---\n")
	if !found {
		return knowledge.Input{}, false, nil
	}
	var about struct {
		Kind     string   `yaml:"kind"`
		Title    string   `yaml:"title"`
		Services []string `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(head), &about); err != nil {
		return knowledge.Input{}, true, errFrontMatter
	}
	if !knowledge.ValidKind(about.Kind) {
		return knowledge.Input{}, false, nil
	}
	entry := knowledge.Input{Kind: about.Kind, Title: about.Title, Body: strings.TrimSpace(body), Services: about.Services}
	if entry.Title == "" {
		entry.Title = strings.TrimSuffix(path.Base(file), specfiles.MarkdownExt)
		if first, after, _ := strings.Cut(entry.Body, "\n"); strings.HasPrefix(first, "# ") {
			entry.Title, entry.Body = strings.TrimSpace(first[2:]), after
		}
	}
	return entry, true, nil
}
