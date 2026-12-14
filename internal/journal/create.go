package journal

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/dstotijn/go-notion"
	"github.com/zhuochun/notion-toolset/internal/notionops"
	"github.com/zhuochun/notion-toolset/transformer"
)

type journalPageCreator struct {
	client       *notion.Client
	databaseID   string
	relationName string
	relation     notion.DatabaseProperty
	weeklyIDs    map[string]string
}

func (c *journalPageCreator) createPage(template string, builder notionops.PageBuilder, relatedTitles []string, debug bool, logger *log.Logger) (notion.Page, error) {
	propData, err := notionops.Tmpl("CreatePage Properties", template, builder)
	if err != nil {
		return notion.Page{}, err
	}

	props := notion.DatabasePageProperties{}
	if err := json.Unmarshal(propData, &props); err != nil {
		return notion.Page{}, fmt.Errorf("unmarshal Page properties: %w", err)
	}

	ctx := context.TODO()
	if c.relationName != "" {
		if err := c.addRelation(ctx, &props, relatedTitles); err != nil {
			return notion.Page{}, fmt.Errorf("journal relation %q: %w", c.relationName, err)
		}
	}
	if debug {
		logger.Printf("Page properties: %+v", &props)
	}

	return c.client.CreatePage(ctx, notion.CreatePageParams{
		ParentType:             notion.ParentTypeDatabase,
		ParentID:               c.databaseID,
		DatabasePageProperties: &props,
	})
}

func (c *journalPageCreator) addRelation(ctx context.Context, props *notion.DatabasePageProperties, titles []string) error {
	if _, explicit := (*props)[c.relationName]; explicit {
		return nil
	}
	if c.relation.Relation == nil {
		db, err := c.client.FindDatabaseByID(ctx, c.databaseID)
		if err != nil {
			return err
		}
		property := db.Properties[c.relationName]
		if property.Type != notion.DBPropTypeRelation || property.Relation == nil || property.Relation.DatabaseID == "" {
			return fmt.Errorf("expected a relation property with a target database in %s", c.databaseID)
		}
		c.relation = property
	}
	if _, explicit := (*props)[c.relation.ID]; explicit {
		return nil
	}

	links, err := c.findRelatedPages(ctx, titles)
	if err != nil || len(links) == 0 {
		return err
	}
	if *props == nil {
		*props = make(notion.DatabasePageProperties)
	}
	(*props)[c.relationName] = notion.DatabasePageProperty{
		Type: notion.DBPropTypeRelation, Relation: links,
	}
	return nil
}

func (c *journalPageCreator) findRelatedPages(ctx context.Context, titles []string) ([]notion.Relation, error) {
	if len(titles) == 1 {
		if id, ok := c.weeklyIDs[titles[0]]; ok {
			if id == "" {
				return nil, nil
			}
			return []notion.Relation{{ID: id}}, nil
		}
	}

	filters := make([]notion.DatabaseQueryFilter, 0, len(titles))
	for _, title := range titles {
		filters = append(filters, notion.DatabaseQueryFilter{
			Property: "title",
			DatabaseQueryPropertyFilter: notion.DatabaseQueryPropertyFilter{
				Title: &notion.TextPropertyFilter{Equals: title},
			},
		})
	}
	filter := notion.DatabaseQueryFilter{Or: filters}
	if len(filters) == 1 {
		filter = filters[0]
	}
	query := notionops.NewDatabaseQuery(c.client, c.relation.Relation.DatabaseID)
	query.Query.Filter = &filter
	query.Query.Sorts = []notion.DatabaseQuerySort{{Timestamp: notion.SortTimeStampCreatedTime, Direction: notion.SortDirAsc}}

	ids := make(map[string]string, len(titles))
	err := query.ForEach(ctx, 0, nil, func(page notion.Page) error {
		title, err := transformer.GetPageTitle(page)
		if err != nil {
			return err
		}
		if _, seen := ids[title]; !seen {
			ids[title] = page.ID
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(titles) == 1 {
		if c.weeklyIDs == nil {
			c.weeklyIDs = make(map[string]string)
		}
		c.weeklyIDs[titles[0]] = ids[titles[0]]
	}

	links := make([]notion.Relation, 0, len(titles))
	for _, title := range titles {
		if id := ids[title]; id != "" {
			links = append(links, notion.Relation{ID: id})
		}
	}
	return links, nil
}
