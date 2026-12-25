package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// CVE descriptions for the vulnerability report (fork addition). Node scans only store CVE
// numbers and scores, so the hub looks the rest up in the public CVE records of cve.org and
// keeps it. Only CVE numbers are sent, never anything about the network.

// cveAPI is the CVE services endpoint; CVE_API_URL points it at a mirror.
var cveAPI = func() string {
	if u := os.Getenv("CVE_API_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "https://cveawg.mitre.org/api/cve"
}()

const (
	cveKeep     = 60 * 24 * time.Hour
	cveMaxIDs   = 60
	cveWorkers  = 6
	cveDeadline = 25 * time.Second
)

var reCVE = regexp.MustCompile(`^CVE-\d{4}-\d{4,7}$`)

// cveInfo is what the report needs of a CVE record.
type cveInfo struct {
	Summary  string   `json:"summary,omitempty"`
	Fixed    []string `json:"fixed,omitempty"`    // first versions with the fix
	Last     []string `json:"last,omitempty"`     // last affected versions, when no fix is named
	Solution string   `json:"solution,omitempty"` // the record's own solution or workaround
	Rejected bool     `json:"rejected,omitempty"`
}

var errCVEUnknown = errors.New("no such CVE record")

// cveInfoRoute answers POST /api/beszel/cve-info {"ids": [...]}: what is known about each,
// looking up what isn't stored yet. Ids left out of info couldn't be looked up.
func (h *Hub) cveInfoRoute(e *core.RequestEvent) error {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Invalid request", err)
	}
	var ids []string
	for _, id := range body.IDs {
		if id = strings.ToUpper(strings.TrimSpace(id)); reCVE.MatchString(id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > cveMaxIDs {
		return e.BadRequestError(fmt.Sprintf("At most %d CVEs at a time", cveMaxIDs), nil)
	}
	info, failed := h.cveLookup(e.Request.Context(), ids)
	out := map[string]any{"info": info}
	if failed != nil {
		out["error"] = failed.Error()
	}
	return e.JSON(http.StatusOK, out)
}

func (h *Hub) cveLookup(ctx context.Context, ids []string) (map[string]cveInfo, error) {
	out := map[string]cveInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	var rows []struct {
		Cve     string `db:"cve"`
		Info    string `db:"info"`
		Fetched int64  `db:"fetched"`
	}
	_ = h.DB().Select("cve", "info", "fetched").From("cve_info").Where(dbx.In("cve", args...)).All(&rows)
	fresh := map[string]bool{}
	for _, r := range rows {
		var in cveInfo
		if json.Unmarshal([]byte(r.Info), &in) == nil {
			out[r.Cve] = in // an old copy still beats none if the lookup fails
			fresh[r.Cve] = time.Since(time.UnixMilli(r.Fetched)) < cveKeep
		}
	}

	ctx, cancel := context.WithTimeout(ctx, cveDeadline)
	defer cancel()
	work := make(chan string, len(ids))
	for _, id := range ids {
		if !fresh[id] {
			work <- id
		}
	}
	close(work)
	var mu sync.Mutex
	var wg sync.WaitGroup
	var failed error
	for range cveWorkers {
		wg.Go(func() {
			for id := range work {
				in, err := fetchCVE(ctx, id)
				if err != nil && !errors.Is(err, errCVEUnknown) {
					mu.Lock()
					failed = err
					mu.Unlock()
					cancel() // cve.org can't be reached: don't try the rest one by one
					return
				}
				mu.Lock()
				out[id] = in
				h.saveCVE(id, in)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if failed != nil && errors.Is(failed, context.Canceled) {
		failed = errors.New("the CVE lookup was interrupted")
	}
	return out, failed
}

func (h *Hub) saveCVE(id string, in cveInfo) {
	rec, err := h.FindFirstRecordByData("cve_info", "cve", id)
	if err != nil {
		col, err := h.FindCachedCollectionByNameOrId("cve_info")
		if err != nil {
			return
		}
		rec = core.NewRecord(col)
		rec.Set("cve", id)
	}
	rec.Set("info", in)
	rec.Set("fetched", time.Now().UnixMilli())
	if err := h.SaveNoValidate(rec); err != nil {
		h.Logger().Warn("CVE info", "cve", id, "err", err)
	}
}

var cveClient = &http.Client{Timeout: 10 * time.Second}

func fetchCVE(ctx context.Context, id string) (cveInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cveAPI+"/"+id, nil)
	if err != nil {
		return cveInfo{}, err
	}
	res, err := cveClient.Do(req)
	if err != nil {
		return cveInfo{}, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return cveInfo{}, errCVEUnknown
	}
	if res.StatusCode != http.StatusOK {
		return cveInfo{}, fmt.Errorf("cve.org answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return cveInfo{}, err
	}
	return parseCVE(b)
}

type cveText struct {
	Lang  string `json:"lang"`
	Value string `json:"value"`
}

func parseCVE(b []byte) (cveInfo, error) {
	var rec struct {
		Meta struct {
			State string `json:"state"`
		} `json:"cveMetadata"`
		Containers struct {
			CNA struct {
				Descriptions []cveText `json:"descriptions"`
				Solutions    []cveText `json:"solutions"`
				Workarounds  []cveText `json:"workarounds"`
				Affected     []struct {
					Versions []struct {
						Status          string `json:"status"`
						Type            string `json:"versionType"`
						LessThan        string `json:"lessThan"`
						LessThanOrEqual string `json:"lessThanOrEqual"`
					} `json:"versions"`
				} `json:"affected"`
			} `json:"cna"`
		} `json:"containers"`
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return cveInfo{}, err
	}
	if rec.Meta.State == "REJECTED" {
		return cveInfo{Rejected: true}, nil
	}
	english := func(list []cveText) string {
		for _, t := range list {
			if t.Lang == "" || strings.HasPrefix(strings.ToLower(t.Lang), "en") {
				return strings.Join(strings.Fields(t.Value), " ")
			}
		}
		return ""
	}
	cna := rec.Containers.CNA
	desc := english(cna.Descriptions)
	in := cveInfo{Summary: brief(desc, 240), Solution: brief(english(cna.Solutions), 200)}
	if in.Solution == "" {
		in.Solution = brief(english(cna.Workarounds), 200)
	}
	add := func(list *[]string, v string) {
		v = strings.TrimRight(strings.TrimPrefix(v, "v"), ".-,;:)")
		if reVersion.MatchString(v) && !slices.Contains(*list, v) && len(*list) < 4 {
			*list = append(*list, v)
		}
	}
	// ranges of more than one product (distribution packages) would mix their versions
	if len(cna.Affected) == 1 {
		for _, v := range cna.Affected[0].Versions {
			if v.Type == "git" || v.Status == "unaffected" {
				continue
			}
			add(&in.Fixed, v.LessThan)
			add(&in.Last, v.LessThanOrEqual)
		}
	}
	if len(in.Fixed) == 0 {
		for _, m := range reBefore.FindAllStringSubmatch(desc, -1) {
			add(&in.Fixed, m[1])
		}
	}
	if len(in.Fixed) == 0 && len(in.Last) == 0 {
		for _, m := range reThrough.FindAllStringSubmatch(desc, -1) {
			add(&in.Last, m[1]+m[2])
		}
	}
	if len(in.Fixed) > 0 {
		in.Last = nil
	}
	return in, nil
}

var (
	reVersion = regexp.MustCompile(`^\d[\w.\-]*$`)
	reBefore  = regexp.MustCompile(`(?i)\b(?:before|prior to|earlier than|fixed in)\s+(?:versions?\s+)?v?(\d[\w.\-]*)`)
	reThrough = regexp.MustCompile(`(?i)\b(?:through|up to(?: and including)?)\s+(?:versions?\s+)?v?(\d[\w.\-]*)|v?(\d[\w.\-]*) and (?:earlier|below|prior)`)
	reSentEnd = regexp.MustCompile(`[.!?] +[A-Z]`)
)

// brief keeps whole sentences up to about limit characters, at least part of the first.
func brief(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := 0
	for _, m := range reSentEnd.FindAllStringIndex(s, -1) {
		if m[0]+1 > limit {
			break
		}
		end = m[0] + 1
	}
	if end > 40 {
		return s[:end]
	}
	cut := strings.LastIndexByte(s[:limit], ' ')
	if cut <= 0 {
		cut = limit
	}
	return strings.ToValidUTF8(strings.TrimRight(s[:cut], " ,;:"), "") + "..."
}
