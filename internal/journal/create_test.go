package journal

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dstotijn/go-notion"
	"github.com/zhuochun/notion-toolset/internal/config"
	"github.com/zhuochun/notion-toolset/internal/notiontest"
)

func TestJournalRunCreatesRelations(t *testing.T) {
	const empty = `{"object":"list","results":[],"has_more":false}`
	for _, tc := range []struct {
		name          string
		weekly        bool
		property      string
		targetTitles  []string
		targetResults []string
		want          []string
	}{
		{"daily finds the containing week", false, "周回顾", []string{"2024-12-30/2025-01-05"}, []string{"2024-12-30/2025-01-05"}, []string{"related-0"}},
		{"weekly finds days across a year boundary", true, "每日回顾",
			[]string{"2024-12-30", "2024-12-31", "2025-01-01", "2025-01-02", "2025-01-03", "2025-01-04", "2025-01-05"},
			[]string{"2025-01-05", "2024-12-30", "2025-01-05"}, []string{"related-1", "related-0"}},
		{"daily creates even with no match", false, "周回顾", []string{"2024-12-30/2025-01-05"}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var created []notion.DatabasePageProperties
			lookups := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/databases/source/query":
					io.WriteString(w, empty)
				case "/v1/databases/source":
					fmt.Fprintf(w, `{"object":"database","id":"source","properties":{%q:{"type":"relation","id":"rel","relation":{"database_id":"target"}}}}`, tc.property)
				case "/v1/databases/target/query":
					lookups++
					var query notion.DatabaseQuery
					if err := json.NewDecoder(r.Body).Decode(&query); err != nil || query.Filter == nil {
						t.Errorf("decode related query: %v", err)
						http.Error(w, "invalid query", http.StatusBadRequest)
						return
					}
					filters := query.Filter.Or
					if len(filters) == 0 {
						filters = []notion.DatabaseQueryFilter{*query.Filter}
					}
					var titles []string
					for _, filter := range filters {
						if filter.Property != "title" || filter.Title == nil {
							t.Errorf("expected a title filter: %+v", filter)
							continue
						}
						titles = append(titles, filter.Title.Equals)
					}
					if !reflect.DeepEqual(titles, tc.targetTitles) {
						t.Errorf("related titles = %v, want %v", titles, tc.targetTitles)
					}
					var results []string
					for i, title := range tc.targetResults {
						results = append(results, fmt.Sprintf(`{"object":"page","id":"related-%d","parent":{"type":"database_id","database_id":"target"},"properties":{"Name":{"type":"title","id":"title","title":[{"type":"text","plain_text":%q,"text":{"content":%q}}]}}}`, i, title, title))
					}
					fmt.Fprintf(w, `{"object":"list","results":[%s],"has_more":false}`, strings.Join(results, ","))
				case "/v1/pages":
					var payload struct {
						Properties notion.DatabasePageProperties `json:"properties"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("decode new page: %v", err)
					}
					created = append(created, payload.Properties)
					io.WriteString(w, `{"object":"page","id":"created","parent":{"type":"database_id","database_id":"source"},"properties":{}}`)
				default:
					t.Errorf("unexpected Notion request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			client := notiontest.Client(t, server.URL)
			now := func() time.Time { return time.Date(2024, 12, 29, 23, 0, 0, 0, time.FixedZone("SGT", 8*3600)) }
			props := `{"Name":{"title":[{"text":{"content":"{{.Title}}"}}]}}`
			limit := 2
			var err error
			if tc.weekly {
				limit = 1
				d := WeeklyJournal{Client: client, Now: now, WeeklyJournalConfig: config.WeeklyJournalConfig{
					DatabaseID: "source", Limit: limit, RelationName: tc.property, PageProperties: props,
				}}
				err = d.Run()
			} else {
				d := DailyJournal{Client: client, Now: now, DailyJournalConfig: config.DailyJournalConfig{
					DatabaseID: "source", Limit: limit, RelationName: tc.property, PageProperties: props,
				}}
				err = d.Run()
			}
			if err != nil || len(created) != limit || lookups != 1 {
				t.Fatalf("run error = %v, created %d (want %d), related lookups %d (want 1)", err, len(created), limit, lookups)
			}
			for _, props := range created {
				var ids []string
				for _, link := range props[tc.property].Relation {
					ids = append(ids, link.ID)
				}
				if !reflect.DeepEqual(ids, tc.want) {
					t.Errorf("created relation = %v, want %v", ids, tc.want)
				}
			}
		})
	}
}
