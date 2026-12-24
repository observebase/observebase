package transcript

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/objects"
)

const (
	KindCustomAgent    = "custom_agent"
	KindObserver       = "observer"
	KindConnectedAgent = "connected_agent"
	KindServiceAccount = "service_account"
	KindExternalAgent  = "a2a"
)

type FolderName struct {
	Name       string
	AdminsOnly bool
}

type DefinitionInput struct {
	Kind         string
	Name         string
	Instructions string
	Reads        string
	Folders      []FolderName
	Datasources  []string
}

func BuildDefinition(in DefinitionInput, reader objects.Reader) (Definition, int) {
	rule := reader.TitleRule(false)
	names := make([]string, 0, len(in.Folders))
	leftOut := 0
	for _, f := range in.Folders {
		if rule.Show(f.AdminsOnly, false) == objects.LeftOut {
			leftOut++
			continue
		}
		names = append(names, f.Name)
	}
	return Definition{
		Kind:         in.Kind,
		Name:         in.Name,
		Instructions: in.Instructions,
		Scope:        scopeSentence(in.Reads, names, in.Datasources),
	}, leftOut
}

func scopeSentence(reads string, folders, datasources []string) string {
	verb := "Reads"
	if reads != "" {
		verb = reads + " can read"
	}
	var parts []string
	if len(folders) > 0 {
		parts = append(parts, plural("folder", folders)+" "+list(folders))
	}
	if len(datasources) > 0 {
		parts = append(parts, plural("datasource", datasources)+" "+list(datasources))
	}
	if len(parts) == 0 {
		return verb + " nothing."
	}
	return verb + " " + strings.Join(parts, " and ") + "."
}

func plural(noun string, items []string) string {
	if len(items) == 1 {
		return "the " + noun
	}
	return "the " + noun + "s"
}

func list(items []string) string {
	switch len(items) {
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

type DefinitionReads interface {
	GetDefinitionAgent(ctx context.Context, id pgtype.UUID) (dbsqlc.GetDefinitionAgentRow, error)
	ListFolderNamesByID(ctx context.Context, ids []pgtype.UUID) ([]dbsqlc.ListFolderNamesByIDRow, error)
}

func ReadPickedDefinition(ctx context.Context, q DefinitionReads, agent pgtype.UUID, writer string, writerFolders []FolderName, reader objects.Reader) (Definition, int, error) {
	row, err := q.GetDefinitionAgent(ctx, agent)
	if err != nil {
		return Definition{}, 0, fmt.Errorf("read the picked agent definition: %w", err)
	}
	def, left := BuildDefinition(DefinitionInput{Kind: KindCustomAgent, Name: row.Name, Instructions: row.Instructions, Reads: writer, Folders: writerFolders}, reader)
	return def, left, nil
}

func ReadDefinition(ctx context.Context, q DefinitionReads, agent pgtype.UUID, reads string, requesterFolders []FolderName, reader objects.Reader) (Definition, int, error) {
	row, err := q.GetDefinitionAgent(ctx, agent)
	if err != nil {
		return Definition{}, 0, fmt.Errorf("read the agent definition: %w", err)
	}
	in := DefinitionInput{Name: row.Name, Instructions: row.Instructions}
	unread := 0
	switch row.Kind {
	case "custom":
		in.Kind = KindCustomAgent
		in.Datasources = row.DatasourceUids
		folders, err := q.ListFolderNamesByID(ctx, row.FolderIds)
		if err != nil {
			return Definition{}, 0, fmt.Errorf("read the agent folders: %w", err)
		}
		for _, f := range folders {
			if f.AdminsOnly && reader.InRun {
				unread++
				continue
			}
			in.Folders = append(in.Folders, FolderName{Name: f.Title, AdminsOnly: f.AdminsOnly})
		}
	case "builtin":
		in.Kind, in.Name, in.Instructions = KindObserver, "Observer", ""
		in.Reads, in.Folders = reads, requesterFolders
	case "service_account":
		in.Kind = KindServiceAccount
		in.Reads, in.Folders = in.Name, requesterFolders
	case "a2a":
		in.Kind = KindExternalAgent
		in.Reads, in.Folders = reads, requesterFolders
	default:
		in.Kind = KindConnectedAgent
		in.Reads, in.Folders = reads, requesterFolders
	}
	def, left := BuildDefinition(in, reader)
	return def, left + unread, nil
}
