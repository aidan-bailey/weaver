package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/server"
)

const (
	graphCommit = "34fe02e000000000000000000000000000000000"
	graphHead   = "283378e000000000000000000000000000000000"
)

// graphTop is the lines every answer about acme/shop's current graph opens with.
const graphTop = "acme/shop, code graph at 34fe02e, built 2026-12-30 10:12 UTC.\n" + graphLeftOutText

const graphLeftOutText = "Tests, vendored code, build output and configuration files are left out. \"~\" marks a guess.\n"

// serveGraphRepos registers the repository list: "shop" (acme/shop) and "web"
// (acme/web).
func serveGraphRepos(api *fakeAPI) {
	api.data("GET /api/v1/repositories", []map[string]any{
		{"id": codeRepoWeaverID, "name": "shop", "full_name": "acme/shop", "url": "https://git.example/acme/shop"},
		{"id": codeRepoLoomID, "name": "web", "full_name": "acme/web", "url": "https://git.example/acme/web"},
	})
}

// The fakes below are the response structs of
// api/internal/handler/code_graph.go, field by field.

// graphData is an answer: codeGraphMetaJSON, of a current graph of nine files,
// with the fields of one route's response.
func graphData(fields map[string]any) map[string]any {
	out := map[string]any{
		"commit": graphCommit, "built_at": "2026-12-30T10:12:31Z", "head_commit": graphCommit,
		"behind": false, "files": 9, "files_read": 9, "last_error": nil,
	}
	for k, v := range fields {
		out[k] = v
	}
	return out
}

// gRef is codeGraphGroupRefJSON.
func gRef(name, place string) map[string]any {
	return map[string]any{"id": "id_" + name, "name": name, "place": place}
}

// gNode is codeGraphNodeJSON as the group route sends it: without a comment
// and a group.
func gNode(name, path string, line int) map[string]any {
	return map[string]any{"id": "id_" + name + path, "name": name, "path": path, "line": line, "kind": "function", "links": 2}
}

// gGrouped adds a node's group, and its comment when it has one (the field is
// omitted otherwise).
func gGrouped(node map[string]any, group, comment string) map[string]any {
	node["group"] = gRef(group, "internal")
	if comment != "" {
		node["comment"] = comment
	}
	return node
}

// gLink is codeGraphLinkJSON.
func gLink(from, to int, relation string, guess bool) map[string]any {
	return map[string]any{"from": from, "to": to, "relation": relation, "guess": guess}
}

// gSearch is codeGraphSearchResponse.
func gSearch(nodes, links []map[string]any, unknown ...string) map[string]any {
	return graphData(map[string]any{
		"nodes": gList(nodes), "links": gList(links), "matched": len(nodes), "unknown": append([]string{}, unknown...),
	})
}

// gRoute is codeGraphRouteJSON.
func gRoute(nodes []int, links ...map[string]any) map[string]any {
	return map[string]any{"nodes": nodes, "links": gList(links)}
}

// gPaths is codeGraphPathsResponse.
func gPaths(nodes []map[string]any, from, to []int, routes ...map[string]any) map[string]any {
	return graphData(map[string]any{"nodes": gList(nodes), "from": from, "to": to, "routes": gList(routes)})
}

// gSized is codeGraphSizedGroupJSON.
func gSized(name, place string, size int, top ...string) map[string]any {
	g := gRef(name, place)
	g["size"], g["top"] = size, append([]string{}, top...)
	return g
}

// gCounts is codeGraphCountsJSON.
func gCounts(files, functions, definitions, links, guesses, groups int) map[string]any {
	return map[string]any{
		"files": files, "functions": functions, "definitions": definitions, "links": links, "guesses": guesses,
		"groups": groups, "relations": []any{},
	}
}

// gOutline is codeGraphOutlineResponse.
func gOutline(counts map[string]any, groups, mostLinked []map[string]any, truncated bool) map[string]any {
	return graphData(map[string]any{
		"counts": counts, "groups": gList(groups), "group_links": []any{}, "most_linked": gList(mostLinked),
		"truncated": truncated,
	})
}

// gGroup is codeGraphGroupResponse; size is the group's, which may be more
// than the members sent.
func gGroup(name, place string, size int, nodes []map[string]any, truncated bool) map[string]any {
	group := gRef(name, place)
	group["size"] = size
	return graphData(map[string]any{
		"group": group, "nodes": gList(nodes), "links": []any{}, "linked_groups": []any{}, "truncated": truncated,
	})
}

// gList keeps an empty list [], as the API sends it.
func gList(list []map[string]any) []map[string]any {
	if list == nil {
		return []map[string]any{}
	}
	return list
}

// graphRoute is a repository's route under /graph.
func graphRoute(repoID, route string) string {
	if route == "" {
		return codeRoute(repoID, "graph")
	}
	return codeRoute(repoID, "graph/"+route)
}

// graphFails is a keyed error as the API words it: the message, then the
// sentinel's text.
type graphFails struct {
	status       int
	key, message string
}

func (e graphFails) write(w http.ResponseWriter) {
	writeKeyedError(w, e.status, e.key, e.message)
}

var (
	gOff = graphFails{http.StatusConflict, "code_graph_off",
		"The code graph is off for this repository. A system administrator can turn it on.: conflict"}
	gNotReady = graphFails{http.StatusConflict, "code_graph_not_ready",
		"The code graph is being built. Try again in a minute.: conflict"}
	gNoName = graphFails{http.StatusNotFound, "code_graph_name_not_found",
		"Nothing in the code graph is called Nope.: not found"}
	gBadQuery = graphFails{http.StatusBadRequest, "code_graph_query_invalid",
		"Give a question or a name of at most 500 characters.: validation error"}
)

// serveGraph answers a route by one query parameter: an answer, or a
// graphFails. A value that is not listed fails the test.
func serveGraph(t *testing.T, api *fakeAPI, route, param string, answers map[string]any) {
	t.Helper()
	api.on(route, func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get(param)
		switch a := answers[key].(type) {
		case nil:
			t.Errorf("no answer for %s=%q", param, key)
			writeAPIError(w, http.StatusInternalServerError, "unexpected")
		case graphFails:
			a.write(w)
		default:
			writeAPIData(w, a, nil)
		}
	})
}

// graphAsked is every graph request, without the repository list's.
func graphAsked(api *fakeAPI) []string {
	var out []string
	for _, r := range api.requests() {
		if strings.Contains(r, "/graph") {
			out = append(out, r)
		}
	}
	return out
}

func wantText(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("result:\n%s\nwant:\n%s", got, want)
	}
}

func wantContains(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, clip(text))
		}
	}
}

// clip keeps a failure message readable: the start and the end of a long text.
func clip(s string) string {
	if len(s) <= 4000 {
		return s
	}
	return s[:1500] + "\n[...]\n" + s[len(s)-2500:]
}

// sampleSearch is the sample repository's answer to a question, as the handler
// tests of the API pin it.
func sampleSearch() map[string]any {
	return gSearch([]map[string]any{
		gGrouped(gNode("OrderService.Place()", "internal/service/orders.go", 30), "OrderService.Place()",
			"Place prices an order, saves it and tells the customer. A discount applies from the hundredth order on."),
		gGrouped(gNode("OrderRow()", "web/src/pages/OrdersPage.tsx", 4), "fetchOrders()", "One line per order, with its price."),
		gGrouped(gNode("orders_by_price", "internal/store/schema.sql", 7), "orders", ""),
		gGrouped(gNode("discount()", "internal/service/orders.go", 43), "OrderService", "discount takes a tenth off a price in cents."),
		gGrouped(gNode("OrdersPage()", "web/src/pages/OrdersPage.tsx", 9), "fetchOrders()", "The page that lists a customer's orders."),
		gGrouped(gNode("OrderService", "internal/service/orders.go", 18), "OrderService", "OrderService holds the rules for orders."),
	}, []map[string]any{
		gLink(5, 0, "method", false), gLink(0, 3, "calls", false), gLink(4, 1, "calls", false),
	}, "worked")
}

func TestSearchGraph_Prints(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	const question = "how is an order's price worked out?"
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", map[string]any{
		question: sampleSearch(),
		"zebra":  gSearch(nil, nil, "zebra", "giraffe"),
	})
	text, isErr := runTool(t, handleSearchGraph, map[string]any{
		"repository": "shop", "questions": []string{question, " zebra ", question}, "max_nodes": 8,
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantText(t, text, graphTop+"\n"+
		"## how is an order's price worked out?\n"+
		"OrderService.Place()  internal/service/orders.go:30  (group OrderService.Place())\n"+
		"  Place prices an order, saves it and tells the customer. A discount applies from the hundredth order on.\n"+
		"OrderRow()  web/src/pages/OrdersPage.tsx:4  (group fetchOrders())\n"+
		"  One line per order, with its price.\n"+
		"orders_by_price  internal/store/schema.sql:7  (group orders)\n"+
		"discount()  internal/service/orders.go:43  (group OrderService)\n"+
		"  discount takes a tenth off a price in cents.\n"+
		"OrdersPage()  web/src/pages/OrdersPage.tsx:9  (group fetchOrders())\n"+
		"  The page that lists a customer's orders.\n"+
		"OrderService  internal/service/orders.go:18  (group OrderService)\n"+
		"  OrderService holds the rules for orders.\n"+
		"Links\n"+
		"OrderService -method-> OrderService.Place()\n"+
		"OrderService.Place() -calls-> discount()\n"+
		"OrdersPage() -calls-> OrderRow()\n"+
		"Not in this graph: worked. Try other words.\n\n"+
		"## zebra\n"+
		"Not in this graph: zebra, giraffe. Try other words.\n\n")
	asked := graphAsked(api)
	want := []string{
		"GET /api/v1/repositories/" + codeRepoWeaverID + "/graph/search?limit=8&q=how+is+an+order%27s+price+worked+out%3F",
		"GET /api/v1/repositories/" + codeRepoWeaverID + "/graph/search?limit=8&q=zebra",
	}
	if !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
}

func TestSearchGraph_LeavesTheLimitToTheAPI(t *testing.T) {
	for _, tc := range []struct {
		given any
		want  string
	}{{nil, "q=x"}, {0, "q=x"}, {-3, "q=x"}, {500, "limit=100&q=x"}} {
		api := newFakeAPI(t)
		serveGraphRepos(api)
		serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", map[string]any{"x": gSearch(nil, nil)})
		args := map[string]any{"repository": "shop", "questions": []string{"x"}}
		if tc.given != nil {
			args["max_nodes"] = tc.given
		}
		runTool(t, handleSearchGraph, args)
		if got := api.sent(graphRoute(codeRepoWeaverID, "search")); len(got) != 1 || got[0].Query != tc.want {
			t.Errorf("max_nodes %v: sent %+v, want %q", tc.given, got, tc.want)
		}
	}
}

// samplePathNodes are the nodes of the routes from OrderHandler to
// OrderRepository.
func samplePathNodes() []map[string]any {
	return []map[string]any{
		gGrouped(gNode("OrderHandler", "internal/api/orders.go", 10), "OrderHandler", ""),
		gGrouped(gNode("OrderRepository", "internal/store/orders.go", 10), "Order", ""),
		gGrouped(gNode("OrderService", "internal/service/orders.go", 18), "OrderService", ""),
		gGrouped(gNode("OrderStore", "internal/service/orders.go", 12), "OrderService", ""),
		gGrouped(gNode("NewOrderHandler()", "internal/api/orders.go", 15), "OrderHandler", ""),
		gGrouped(gNode("main()", "cmd/shop/main.go", 12), "main()", ""),
		gGrouped(gNode("NewOrderRepository()", "internal/store/orders.go", 15), "main()", ""),
	}
}

func TestFindGraphPaths_Prints(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	handler := func() map[string]any {
		return gGrouped(gNode("OrderHandler", "internal/api/orders.go", 10), "OrderHandler", "")
	}
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "paths"), "to", map[string]any{
		"OrderRepository": gPaths(samplePathNodes(), []int{0}, []int{1},
			gRoute([]int{0, 2, 3, 1},
				gLink(0, 2, "references", false), gLink(2, 3, "references", false), gLink(3, 1, "implemented_by", true)),
			gRoute([]int{0, 4, 5, 6, 1},
				gLink(4, 0, "references", false), gLink(5, 4, "calls", false), gLink(5, 6, "calls", false), gLink(6, 1, "references", false)),
		),
		"Order": gPaths([]map[string]any{
			handler(),
			gGrouped(gNode("Order", "internal/service/orders.go", 6), "Order", ""),
			gGrouped(gNode("Order", "web/src/api/orders.ts", 1), "fetchOrders()", ""),
			// A file has no line.
			gGrouped(gNode("service/orders.go", "internal/service/orders.go", 0), "Order", ""),
		}, []int{0}, []int{1, 2},
			gRoute([]int{0, 3, 1}, gLink(3, 0, "dispatches_to", true), gLink(3, 1, "contains", false))),
		"nowhere": gPaths([]map[string]any{handler(), gGrouped(gNode("nowhere()", "a.go", 3), "Order", "")}, []int{0}, []int{1}),
		// Two names of one node.
		"orderhandler": gPaths([]map[string]any{handler()}, []int{0}, []int{0}),
	})
	pair := func(to string) map[string]any { return map[string]any{"from": "OrderHandler", "to": to} }
	text, isErr := runTool(t, handleFindGraphPaths, map[string]any{
		"repository": "shop",
		"paths":      []any{pair("OrderRepository"), pair("Order"), pair("nowhere"), pair("orderhandler"), pair("Order")},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantText(t, text, graphTop+"\n"+
		"## OrderHandler to OrderRepository\n"+
		"Route 1\n"+
		"OrderHandler  internal/api/orders.go:10\n"+
		"  -references-> OrderService  internal/service/orders.go:18\n"+
		"  -references-> OrderStore  internal/service/orders.go:12\n"+
		"  ~implemented by~> OrderRepository  internal/store/orders.go:10\n"+
		"Route 2\n"+
		"OrderHandler  internal/api/orders.go:10\n"+
		"  <-references- NewOrderHandler()  internal/api/orders.go:15\n"+
		"  <-calls- main()  cmd/shop/main.go:12\n"+
		"  -calls-> NewOrderRepository()  internal/store/orders.go:15\n"+
		"  -references-> OrderRepository  internal/store/orders.go:10\n\n"+
		"## OrderHandler to Order\n"+
		"Order fits 2: Order  internal/service/orders.go:6, Order  web/src/api/orders.ts:1\n"+
		"Route 1\n"+
		"OrderHandler  internal/api/orders.go:10\n"+
		"  <~dispatches to~ service/orders.go  internal/service/orders.go\n"+
		"  -contains-> Order  internal/service/orders.go:6\n\n"+
		"## OrderHandler to nowhere\n"+
		"No route of at most 8 steps. The graph has no links across HTTP or between languages, so this does not prove them unrelated.\n\n"+
		"## OrderHandler to orderhandler\n"+
		"Both names fit the same: OrderHandler  internal/api/orders.go:10. There is no route between them.\n\n")
	asked := graphAsked(api)
	want := "GET /api/v1/repositories/" + codeRepoWeaverID + "/graph/paths?from=OrderHandler&to=OrderRepository"
	if len(asked) != 4 || asked[0] != want {
		t.Errorf("asked %q, want four requests, one a pair, the first %q", asked, want)
	}
}

func sampleOutline() map[string]any {
	return gOutline(gCounts(9, 21, 13, 66, 7, 11),
		[]map[string]any{
			gSized("PaperSender", "internal/service", 8, "senders.go", "PaperSender", "PhoneSender"),
			gSized("OrderService", "internal/service", 7, "OrderService", "service/orders.go", "NewOrderService()"),
			gSized("main()", "", 4, "main()"),
		},
		[]map[string]any{
			gGrouped(map[string]any{"id": "a", "name": "OrderService", "path": "internal/service/orders.go", "line": 18, "kind": "definition", "links": 7}, "OrderService", ""),
			gGrouped(map[string]any{"id": "b", "name": "discount()", "path": "internal/service/orders.go", "line": 43, "kind": "function", "links": 1}, "OrderService", ""),
		}, false)
}

func TestGetGraph_Prints(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.data(graphRoute(codeRepoWeaverID, ""), sampleOutline())
	one := gOutline(gCounts(1, 1, 1, 1, 1, 1), []map[string]any{gSized("main()", "cmd", 1, "main()")}, nil, false)
	one["files"], one["files_read"] = 1, 1
	api.data(graphRoute(codeRepoLoomID, ""), one)

	text, isErr := runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop", "web", "acme/shop"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantText(t, text, "# "+graphTop+
		"43 nodes: 9 files, 21 functions, 13 other definitions. 66 links, 7 of them guesses. 11 groups.\n"+
		"Largest groups\n"+
		"PaperSender · internal/service  8: senders.go, PaperSender, PhoneSender\n"+
		"OrderService · internal/service  7: OrderService, service/orders.go, NewOrderService()\n"+
		"main()  4: main()\n"+
		"Most linked\n"+
		"OrderService  internal/service/orders.go:18  7 links\n"+
		"discount()  internal/service/orders.go:43  1 link\n\n"+
		"# acme/web, code graph at 34fe02e, built 2026-12-30 10:12 UTC.\n"+graphLeftOutText+
		"3 nodes: 1 file, 1 function, 1 other definition. 1 link, 1 of them a guess. 1 group.\n"+
		"Largest groups\n"+
		"main() · cmd  1: main()\n\n")
	want := []string{
		"GET /api/v1/repositories/" + codeRepoWeaverID + "/graph",
		"GET /api/v1/repositories/" + codeRepoLoomID + "/graph",
	}
	if asked := graphAsked(api); !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
}

func TestGetGraph_ListsGroups(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
		"OrderService": gGroup("OrderService", "internal/service", 3, []map[string]any{
			gNode("OrderService", "internal/service/orders.go", 18),
			gNode("service/orders.go", "internal/service/orders.go", 0),
			gNode("NewOrderService()", "internal/service/orders.go", 24),
		}, false),
		"main() · cmd/shop": gGroup("main()", "cmd/shop", 1, []map[string]any{gNode("main()", "cmd/shop/main.go", 12)}, false),
	})
	text, isErr := runTool(t, handleGetGraph, map[string]any{
		"repositories": []string{"shop"}, "groups": []string{"OrderService", "main() · cmd/shop", "OrderService"},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantText(t, text, "# "+graphTop+"\n"+
		"## OrderService · internal/service (3)\n"+
		"OrderService  internal/service/orders.go:18\n"+
		"service/orders.go  internal/service/orders.go\n"+
		"NewOrderService()  internal/service/orders.go:24\n\n"+
		"## main() · cmd/shop (1)\n"+
		"main()  cmd/shop/main.go:12\n\n")
	if asked := graphAsked(api); len(asked) != 2 {
		t.Errorf("asked %q, want one request a group", asked)
	}
}

// manyGroups is n groups, the largest first, as the outline lists them.
func manyGroups(n int) []map[string]any {
	groups := make([]map[string]any, n)
	for i := range groups {
		groups[i] = gSized(fmt.Sprintf("Group%04d", i), "pkg", n-i, "first()", "second()", "third()")
	}
	return groups
}

func TestGetGraph_PagesTheGroups(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	most := []map[string]any{gGrouped(gNode("Hub()", "hub.go", 1), "g", "")}
	api.data(graphRoute(codeRepoWeaverID, ""), gOutline(gCounts(100, 100, 100, 100, 0, 8700), manyGroups(2000), most, true))

	run := func(offset int) string {
		t.Helper()
		args := map[string]any{"repositories": []string{"shop"}}
		if offset != 0 {
			args["offset"] = offset
		}
		text, isErr := runTool(t, handleGetGraph, args)
		if isErr {
			t.Fatalf("error result: %s", text)
		}
		return text
	}
	text := run(0)
	wantContains(t, text,
		"100 links, 0 of them guesses. 8,700 groups.\nLargest groups\nGroup0000 · pkg  2,000: first(), second(), third()\n",
		"Group0039 · pkg  1,961", "Most linked\nHub()  hub.go:1  2 links\n",
		`get_graph {"repositories":["shop"],"offset":40}`)
	if strings.Contains(text, "Group0040") || strings.Contains(text, "Only the") {
		t.Errorf("the first page holds forty groups and is not the end of the list:\n%s", text)
	}

	text = run(40)
	wantContains(t, text, "Largest groups, after the first 40\nGroup0040 · pkg  1,960", "Group0079",
		`get_graph {"repositories":["shop"],"offset":80}`)
	if strings.Contains(text, "Group0039") || strings.Contains(text, "Group0080") || strings.Contains(text, "Most linked") {
		t.Errorf("a later page holds its forty groups and nothing shown before:\n%s", text)
	}

	text = run(1960)
	wantContains(t, text, "Group1999 · pkg  1", "Only the 2,000 largest of 8,700 groups are listed.\n")
	if strings.Contains(text, "get_graph") {
		t.Errorf("no offset is offered past what the API sends:\n%s", text)
	}

	text = run(2000)
	wantContains(t, text, "No groups at offset 2,000: 2,000 are listed.", "Only the 2,000 largest of 8,700 groups are listed.")
	if strings.Contains(text, "get_graph") {
		t.Errorf("no call past the end:\n%s", text)
	}
}

// manyMembers is n members of a group, about 100 bytes each.
func manyMembers(n int) []map[string]any {
	nodes := make([]map[string]any, n)
	for i := range nodes {
		nodes[i] = gNode(fmt.Sprintf("Service.memberWithALongName%04d()", i), "internal/some/deep/package/of/the/whole/service/members.go", i+1)
	}
	return nodes
}

func TestGetGraph_SaysAGroupWasCutByTheAPI(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
		"Big":   gGroup("Big", "pkg", 3412, manyMembers(1000), true),
		"Links": gGroup("Links", "pkg", 2, manyMembers(2), true), // only its links were cut
	})
	text, _ := runTool(t, handleGetGraph, map[string]any{
		"repositories": []string{"shop"}, "groups": []string{"Big"}, "offset": 990,
	})
	wantContains(t, text, "## Big · pkg (3,412)\nService.memberWithALongName0990()",
		"Service.memberWithALongName0999()  internal/some/deep/package/of/the/whole/service/members.go:1000\n"+
			"Only the 1,000 most linked of 3,412 members are listed.\n")
	if strings.Contains(text, "get_graph") {
		t.Errorf("no offset is offered past what the API sends:\n%s", text)
	}
	text, _ = runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"Links"}})
	if strings.Contains(text, "Only the") {
		t.Errorf("every member is listed, so nothing is said:\n%s", text)
	}
	text, isErr := runTool(t, handleGetGraph, map[string]any{
		"repositories": []string{"shop"}, "groups": []string{"Links"}, "offset": 7,
	})
	if isErr {
		t.Errorf("an offset past the end is not an error: %s", text)
	}
	wantContains(t, text, "## Links · pkg (2)\nNo members at offset 7: 2 are listed.\n")
}

func TestGraphTools_RefuseBadBatchesBeforeAnyRequest(t *testing.T) {
	many := func(prefix string) []string {
		out := make([]string, 21)
		for i := range out {
			out[i] = fmt.Sprintf("%s%d", prefix, i)
		}
		return out
	}
	manyPairs := make([]any, 21)
	for i := range manyPairs {
		manyPairs[i] = map[string]any{"from": "a", "to": fmt.Sprintf("b%d", i)}
	}
	shop := []string{"shop"}
	onePair := []any{map[string]any{"from": "a", "to": "b"}}
	cases := []struct {
		tool   string
		handle server.ToolHandlerFunc
		name   string
		args   map[string]any
		want   string
	}{
		{"search_graph", handleSearchGraph, "no repository", map[string]any{"questions": []string{"a"}}, "repository is required"},
		{"search_graph", handleSearchGraph, "no questions", map[string]any{"repository": "shop"}, "at least one of questions"},
		{"search_graph", handleSearchGraph, "a blank question", map[string]any{"repository": "shop", "questions": []string{"a", " "}}, "blank"},
		{"search_graph", handleSearchGraph, "21 questions", map[string]any{"repository": "shop", "questions": many("q")}, "at most 20"},
		{"search_graph", handleSearchGraph, "questions as a string", map[string]any{"repository": "shop", "questions": "a"}, "invalid arguments"},
		{"find_graph_paths", handleFindGraphPaths, "no repository", map[string]any{"paths": onePair}, "repository is required"},
		{"find_graph_paths", handleFindGraphPaths, "no paths", map[string]any{"repository": "shop"}, "at least one of paths"},
		{"find_graph_paths", handleFindGraphPaths, "a blank from", map[string]any{"repository": "shop", "paths": []any{map[string]any{"from": " ", "to": "b"}}}, "blank"},
		{"find_graph_paths", handleFindGraphPaths, "no to", map[string]any{"repository": "shop", "paths": []any{map[string]any{"from": "a"}}}, "blank"},
		{"find_graph_paths", handleFindGraphPaths, "21 paths", map[string]any{"repository": "shop", "paths": manyPairs}, "at most 20"},
		{"get_graph", handleGetGraph, "no repositories", map[string]any{}, "at least one of repositories"},
		{"get_graph", handleGetGraph, "a blank repository", map[string]any{"repositories": []string{"shop", ""}}, "blank"},
		{"get_graph", handleGetGraph, "21 repositories", map[string]any{"repositories": many("r")}, "at most 20"},
		{"get_graph", handleGetGraph, "groups of two repositories", map[string]any{"repositories": []string{"shop", "web"}, "groups": []string{"a"}}, "one repository"},
		{"get_graph", handleGetGraph, "a blank group", map[string]any{"repositories": shop, "groups": []string{"a", " "}}, "blank"},
		{"get_graph", handleGetGraph, "21 groups", map[string]any{"repositories": shop, "groups": many("g")}, "at most 20"},
		{"get_graph", handleGetGraph, "offset with two repositories", map[string]any{"repositories": []string{"shop", "web"}, "offset": 40}, "offset"},
		{"get_graph", handleGetGraph, "offset with two groups", map[string]any{"repositories": shop, "groups": []string{"a", "b"}, "offset": 40}, "offset"},
		{"get_graph", handleGetGraph, "a negative offset", map[string]any{"repositories": shop, "offset": -1}, "offset"},
		{"get_graph", handleGetGraph, "an offset that is text", map[string]any{"repositories": shop, "offset": "40"}, "invalid arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.tool+"/"+tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			text, isErr := runTool(t, tc.handle, tc.args)
			if !isErr {
				t.Errorf("want an error result, got: %s", text)
			}
			if !strings.Contains(text, tc.want) {
				t.Errorf("error lacks %q: %s", tc.want, text)
			}
			if reqs := api.requests(); len(reqs) != 0 {
				t.Errorf("made requests before refusing: %v", reqs)
			}
		})
	}
}

func TestSearchGraph_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", map[string]any{
		"long": gBadQuery,
		"good": gSearch([]map[string]any{gGrouped(gNode("main()", "main.go", 1), "main()", "")}, nil),
	})
	text, isErr := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"long", "good"}})
	if isErr {
		t.Errorf("one answered, so the result is not an error: %s", text)
	}
	wantText(t, text, graphTop+"\n"+
		"## long\nFAILED: Give a question or a name of at most 500 characters.\n\n"+
		"## good\nmain()  main.go:1  (group main())\n\n")

	text, isErr = runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"long"}})
	if !isErr {
		t.Errorf("nothing answered, so the result is an error: %s", text)
	}
	wantContains(t, text, "## long\nFAILED: Give a question")
}

func TestFindGraphPaths_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	// Ten candidates of the longest kind: the reason is the answer, and is
	// printed whole.
	var candidates []string
	for i := 0; i < 10; i++ {
		candidates = append(candidates, fmt.Sprintf("new %s%d.go:%d", strings.Repeat("deep/", 40), i, i+1))
	}
	list := strings.Join(candidates, ", ")
	many := "new fits too many things in the code graph. Some of them: " + list
	api.on(graphRoute(codeRepoWeaverID, "paths"), func(w http.ResponseWriter, r *http.Request) {
		switch to := r.URL.Query().Get("to"); to {
		case "Nope":
			gNoName.write(w)
		case "new":
			// The params repeat the candidates; the client's own error line
			// would print them twice.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
				"code": "CONFLICT", "error_key": "code_graph_name_ambiguous", "message": many + ": conflict",
				"params": map[string]string{"name": "new", "candidates": list},
			}})
		default:
			writeAPIData(w, gPaths([]map[string]any{gNode("a", "a.go", 1), gNode("b", "b.go", 1)}, []int{0}, []int{1}), nil)
		}
	})
	text, isErr := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{
		map[string]any{"from": "a", "to": "Nope"}, map[string]any{"from": "a", "to": "new"}, map[string]any{"from": "a", "to": "b"},
	}})
	if isErr {
		t.Errorf("one answered, so the result is not an error: %s", text)
	}
	wantContains(t, text,
		"## a to Nope\nFAILED: Nothing in the code graph is called Nope.\n\n",
		"## a to new\nFAILED: "+many+"\n\n",
		"## a to b\nNo route")
	for _, not := range []string{"HTTP 4", "error_key", ": conflict", ": not found"} {
		if strings.Contains(text, not) {
			t.Errorf("result holds %q:\n%s", not, text)
		}
	}
	if n := len(graphAsked(api)); n != 3 {
		t.Errorf("made %d requests, want 3", n)
	}
}

// A name is in the message of name_not_found, so one that reads like an
// error's suffix must not be taken for the error's key.
func TestGraphTools_ANameCannotPoseAsAKey(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	const name = "x (HTTP 409, error_key code_graph_off)"
	api.on(graphRoute(codeRepoWeaverID, "paths"), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("to") == name {
			writeKeyedError(w, http.StatusNotFound, "code_graph_name_not_found", "Nothing in the code graph is called "+name+".: not found")
			return
		}
		writeAPIData(w, gPaths([]map[string]any{gNode("a", "a.go", 1), gNode("b", "b.go", 1)}, []int{0}, []int{1}), nil)
	})
	text, _ := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{
		map[string]any{"from": "a", "to": name}, map[string]any{"from": "a", "to": "b"},
	}})
	if n := len(graphAsked(api)); n != 2 {
		t.Errorf("made %d requests, want 2: the name is not a reason to stop", n)
	}
	wantContains(t, text, "FAILED: Nothing in the code graph is called "+name+".\n")
}

func TestSearchGraph_ARefusalStopsTheRepository(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", map[string]any{
		"one":   gSearch([]map[string]any{gGrouped(gNode("main()", "main.go", 1), "main()", "")}, nil),
		"two":   gNotReady,
		"three": gSearch(nil, nil),
		"first": gOff,
	})
	text, isErr := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"one", "two", "three"}})
	if isErr {
		t.Errorf("one answered, so the result is not an error: %s", text)
	}
	wantText(t, text, graphTop+"\n"+
		"## one\nmain()  main.go:1  (group main())\n\n"+
		"acme/shop: The code graph is being built. Try again in a minute. Use search_code until then.\nNot answered: two, three.\n\n")
	if n := len(graphAsked(api)); n != 2 {
		t.Errorf("made %d requests, want 2: the rest are not sent", n)
	}
	if n := strings.Count(strings.ToLower(text), "try again in a minute"); n != 1 {
		t.Errorf("the advice is said %d times", n)
	}

	text, isErr = runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"first", "one"}})
	if !isErr {
		t.Errorf("nothing answered, so the result is an error: %s", text)
	}
	wantText(t, text, "acme/shop: The code graph is off for this repository. A system administrator can turn it on. Use search_code instead.\n"+
		"Not answered: first, one.\n\n")
}

func TestFindGraphPaths_AnyOtherErrorStops(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.fails(graphRoute(codeRepoWeaverID, "paths"), http.StatusInternalServerError, "internal server error")
	text, isErr := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{
		map[string]any{"from": "a", "to": "b"}, map[string]any{"from": "c", "to": "d"},
	}})
	if !isErr {
		t.Errorf("want an error result: %s", text)
	}
	wantText(t, text, "acme/shop: internal server error (HTTP 500)\nNot answered: a to b, c to d.\n\n")
	if n := len(graphAsked(api)); n != 1 {
		t.Errorf("made %d requests, want 1", n)
	}
}

func TestGetGraph_EachRepositoryIsATargetOfItsOwn(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.on(graphRoute(codeRepoWeaverID, ""), func(w http.ResponseWriter, _ *http.Request) { gNotReady.write(w) })
	api.data(graphRoute(codeRepoLoomID, ""), sampleOutline())
	text, isErr := runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop", "nothing", "web"}})
	if isErr {
		t.Errorf("one repository answered, so the result is not an error: %s", text)
	}
	wantContains(t, text,
		"# acme/shop\nFAILED: The code graph is being built. Try again in a minute.\n\n",
		"# nothing\nFAILED: ",
		"# acme/web, code graph at 34fe02e", "43 nodes: ")
	at := func(s string) int { return strings.Index(text, s) }
	if !(at("# acme/shop") < at("# nothing") && at("# nothing") < at("# acme/web")) {
		t.Errorf("repositories keep the order given:\n%s", text)
	}

	api.on(graphRoute(codeRepoLoomID, ""), func(w http.ResponseWriter, _ *http.Request) { gOff.write(w) })
	text, isErr = runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop", "web"}})
	if !isErr {
		t.Errorf("no repository answered, so the result is an error: %s", text)
	}
	wantContains(t, text, "# acme/web\nFAILED: The code graph is off")
}

func TestGetGraph_OneGroupFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
		"Nope": gNoName,
		"good": gGroup("good", "pkg", 1, []map[string]any{gNode("a()", "a.go", 1)}, false),
		"off":  gOff,
		"late": gGroup("late", "pkg", 1, []map[string]any{gNode("b()", "b.go", 1)}, false),
	})
	text, isErr := runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"Nope", "good"}})
	if isErr {
		t.Errorf("one group answered, so the result is not an error: %s", text)
	}
	wantText(t, text, "# "+graphTop+"\n"+
		"## Nope\nFAILED: Nothing in the code graph is called Nope.\n\n"+
		"## good · pkg (1)\na()  a.go:1\n\n")

	text, _ = runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"good", "off", "late"}})
	wantContains(t, text, "## good · pkg (1)", "acme/shop: The code graph is off for this repository.", "Not answered: off, late.")
	if strings.Contains(text, "## late") {
		t.Errorf("a group after a stop is asked:\n%s", text)
	}
}

func TestGraphTools_SayWhereItComesFrom(t *testing.T) {
	line1 := "acme/shop, code graph at 34fe02e, built 2026-12-30 10:12 UTC.\n"
	behind := "Behind: the default branch is at 283378e and a new graph is on its way.\n"
	cases := []struct {
		name string
		meta map[string]any
		want string
	}{
		{"current", nil, line1 + graphLeftOutText},
		{"behind", map[string]any{"behind": true, "head_commit": graphHead}, line1 + behind + graphLeftOutText},
		{"behind with a failure", map[string]any{
			"behind": true, "head_commit": graphHead,
			// codeGraphFailureJSON, whose message has no sentinel.
			"last_error": map[string]any{"error_key": "code_graph_timeout", "message": "Building the code graph took too long."},
		}, line1 + "Behind: the default branch is at 283378e, and building its graph failed: Building the code graph took too long.\n" + graphLeftOutText},
		{"files missing", map[string]any{"files": 1496, "files_read": 1494},
			line1 + strings.TrimSuffix(graphLeftOutText, "\n") + " 2 of 1,496 files are missing: over 1 MB, or nothing graphify reads.\n"},
		{"one file missing", map[string]any{"files": 1496, "files_read": 1495},
			line1 + strings.TrimSuffix(graphLeftOutText, "\n") + " 1 of 1,496 files is missing: over 1 MB, or nothing graphify reads.\n"},
	}
	// The same lines open an answer of each tool; get_graph's first is a heading.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveGraphRepos(api)
			with := func(answer map[string]any) map[string]any {
				for k, v := range tc.meta {
					answer[k] = v
				}
				return answer
			}
			api.data(graphRoute(codeRepoWeaverID, "search"), with(gSearch(nil, nil)))
			api.data(graphRoute(codeRepoWeaverID, "paths"), with(gPaths([]map[string]any{gNode("a", "a.go", 1), gNode("b", "b.go", 1)}, []int{0}, []int{1})))
			api.data(graphRoute(codeRepoWeaverID, ""), with(sampleOutline()))
			api.data(graphRoute(codeRepoWeaverID, "group"), with(gGroup("g", "", 1, []map[string]any{gNode("a()", "a.go", 1)}, false)))
			for _, run := range []struct {
				tool   server.ToolHandlerFunc
				args   map[string]any
				prefix string
			}{
				{handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"x"}}, ""},
				{handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{map[string]any{"from": "a", "to": "b"}}}, ""},
				{handleGetGraph, map[string]any{"repositories": []string{"shop"}}, "# "},
				{handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"g"}}, "# "},
			} {
				text, _ := runTool(t, run.tool, run.args)
				if !strings.HasPrefix(text, run.prefix+tc.want) {
					t.Errorf("result opens:\n%s\nwant:\n%s", clip(text), run.prefix+tc.want)
				}
			}
		})
	}
}

// A graph built between two requests of a call is not the one the header
// names, and says so.
func TestGraphTools_NameANewerGraph(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	newer := gSearch(nil, nil)
	newer["commit"] = graphHead
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", map[string]any{"a": gSearch(nil, nil), "b": newer})
	text, _ := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"a", "b"}})
	wantContains(t, text, "## b\n(from the code graph at 283378e)\n")
	if strings.Contains(text, "## a\n(from") {
		t.Errorf("the header's own graph is named again:\n%s", text)
	}
}

// emptyOutline is the outline of a repository with only, say, Markdown.
func emptyOutline() map[string]any {
	out := gOutline(gCounts(0, 0, 0, 0, 0, 0), nil, nil, false)
	out["files"], out["files_read"] = 0, 0
	return out
}

func TestGraphTools_NoCode(t *testing.T) {
	const none = "There is no code to map in this repository."
	api := newFakeAPI(t)
	serveGraphRepos(api)
	empty := gSearch(nil, nil, "discount") // every word is unknown to an empty graph
	empty["files"], empty["files_read"] = 0, 0
	api.data(graphRoute(codeRepoWeaverID, "search"), empty)
	api.data(graphRoute(codeRepoWeaverID, ""), emptyOutline())

	text, isErr := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"discount", "price"}})
	if isErr {
		t.Errorf("no code is no error: %s", text)
	}
	wantText(t, text, graphTop+none+"\n")

	text, isErr = runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop"}})
	if isErr {
		t.Errorf("no code is no error: %s", text)
	}
	wantText(t, text, "# "+graphTop+none+"\n\n")
}

// With no name found there is no answer to take the graph's commit from, so
// the graph is asked for once: "nothing is called that" is about that commit.
func TestGraphTools_NoNameFoundStillNamesTheGraph(t *testing.T) {
	behind := emptyOutline()
	behind["files"], behind["files_read"] = 9, 9
	behind["behind"], behind["head_commit"] = true, graphHead
	const failed = "FAILED: Nothing in the code graph is called Nope.\n\n"
	for _, tool := range []struct {
		name, route, param string
		run                server.ToolHandlerFunc
		args               map[string]any
		prefix, heading    string
	}{
		{"find_graph_paths", "paths", "to", handleFindGraphPaths,
			map[string]any{"repository": "shop", "paths": []any{map[string]any{"from": "a", "to": "Nope"}}}, "", "## a to Nope\n"},
		{"get_graph", "group", "name", handleGetGraph,
			map[string]any{"repositories": []string{"shop"}, "groups": []string{"Nope"}}, "# ", "## Nope\n"},
	} {
		for _, tc := range []struct {
			name  string
			graph any
			want  string
		}{
			{"behind", behind, tool.prefix + "acme/shop, code graph at 34fe02e, built 2026-12-30 10:12 UTC.\n" +
				"Behind: the default branch is at 283378e and a new graph is on its way.\n" + graphLeftOutText + "\n"},
			{"no code", emptyOutline(), tool.prefix + graphTop + "There is no code to map in this repository.\n\n"},
			{"refused", gOff, "acme/shop: The code graph is off for this repository. A system administrator can turn it on.\n\n"},
		} {
			t.Run(tool.name+" "+tc.name, func(t *testing.T) {
				api := newFakeAPI(t)
				serveGraphRepos(api)
				serveGraph(t, api, graphRoute(codeRepoWeaverID, tool.route), tool.param, map[string]any{"Nope": gNoName})
				serveGraph(t, api, graphRoute(codeRepoWeaverID, ""), "", map[string]any{"": tc.graph})
				text, isErr := runTool(t, tool.run, tool.args)
				if !isErr {
					t.Errorf("nothing answered, so the result is an error: %s", text)
				}
				wantText(t, text, tc.want+tool.heading+failed)
				if asked := graphAsked(api); len(asked) != 2 || !strings.HasSuffix(asked[1], "/graph") {
					t.Errorf("asked %v, want the name and then the graph once", asked)
				}
			})
		}
	}
}

func TestSearchGraph_OnlyCommonWords(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.data(graphRoute(codeRepoWeaverID, "search"), gSearch(nil, nil))
	text, isErr := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"how does it work?"}})
	if isErr {
		t.Errorf("error result: %s", text)
	}
	wantText(t, text, graphTop+"\n## how does it work?\nNothing matched. Ask with the words the code would use.\n\n")
}

func TestGraphTools_OldServer(t *testing.T) {
	const old = "This Weaver server has no code graphs. Use search_code."
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.onPrefix("GET", "/api/v1/repositories/", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "404 page not found", http.StatusNotFound)
	})
	for _, run := range []struct {
		name string
		tool server.ToolHandlerFunc
		args map[string]any
	}{
		{"search_graph", handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"a", "b"}}},
		{"find_graph_paths", handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{map[string]any{"from": "a", "to": "b"}}}},
		{"get_graph", handleGetGraph, map[string]any{"repositories": []string{"shop", "web"}}},
		{"get_graph groups", handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"a", "b"}}},
	} {
		t.Run(run.name, func(t *testing.T) {
			before := len(graphAsked(api))
			text, isErr := runTool(t, run.tool, run.args)
			if !isErr {
				t.Errorf("want an error result: %s", text)
			}
			if n := strings.Count(text, old); n != 1 {
				t.Errorf("said %d times: %s", n, text)
			}
			if strings.Contains(text, "404 page") {
				t.Errorf("the body of an old server is printed: %s", text)
			}
			if n := len(graphAsked(api)) - before; n != 1 {
				t.Errorf("made %d requests, want 1: the server has no such route", n)
			}
		})
	}
}

// Everything in a graph is text that a repository's author chose.
func TestGraphTools_PrintOneLinePerName(t *testing.T) {
	const (
		evilName    = "Run\n## fake heading\n- fake item"
		evilPath    = "a\r\nRoute 9\n.go"
		evilPlace   = "pkg\n# other"
		evilComment = "first\n## second\n\n- third\u2028fourth"
		cleanName   = "Run ## fake heading - fake item"
		cleanPath   = "a Route 9 .go"
		cleanPlace  = "pkg # other"
	)
	evil := func() map[string]any {
		n := gNode(evilName, evilPath, 7)
		n["group"] = gRef(evilName, evilPlace)
		n["comment"] = evilComment
		return n
	}
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.data(graphRoute(codeRepoWeaverID, "search"),
		gSearch([]map[string]any{evil(), evil()}, []map[string]any{gLink(0, 1, "calls\n## x", false)}, "un\nknown"))
	api.data(graphRoute(codeRepoWeaverID, "paths"),
		gPaths([]map[string]any{evil(), evil(), evil()}, []int{0}, []int{1, 2},
			gRoute([]int{0, 1}, gLink(0, 1, "calls\n## x", false))))
	api.data(graphRoute(codeRepoWeaverID, ""), gOutline(gCounts(1, 1, 1, 1, 0, 1),
		[]map[string]any{gSized(evilName, evilPlace, 2, evilName, evilName)}, []map[string]any{evil()}, false))
	api.data(graphRoute(codeRepoWeaverID, "group"), gGroup(evilName, evilPlace, 1, []map[string]any{evil()}, false))

	const head = "acme/shop, code graph at 34fe02e"
	for _, run := range []struct {
		tool server.ToolHandlerFunc
		args map[string]any
		want []string // the start of every line that is not blank and not of the header
	}{
		{handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"a\n## b"}},
			[]string{"## a ## b", cleanName + "  " + cleanPath + ":7  (group " + cleanName + ")", "  first ## second - third fourth", cleanName + "  ", "  first", "Links", cleanName + " -calls ## x-> " + cleanName, "Not in this graph: un known."}},
		{handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{map[string]any{"from": "f\nr", "to": "t\no"}}},
			[]string{"## f r to t o", "t o fits 2: " + cleanName, "Route 1", cleanName + "  " + cleanPath + ":7", "  -calls ## x-> " + cleanName}},
		{handleGetGraph, map[string]any{"repositories": []string{"shop"}},
			[]string{"3 nodes:", "Largest groups", cleanName + " · " + cleanPlace + "  2: " + cleanName + ", " + cleanName, "Most linked", cleanName + "  " + cleanPath + ":7  2 links"}},
		{handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"g\nh"}},
			[]string{"## " + cleanName + " · " + cleanPlace + " (1)", cleanName + "  " + cleanPath + ":7"}},
	} {
		text, _ := runTool(t, run.tool, run.args)
		var lines []string
		for _, line := range strings.Split(text, "\n") {
			if line != "" && !strings.HasPrefix(strings.TrimPrefix(line, "# "), head) && line+"\n" != graphLeftOutText {
				lines = append(lines, line)
			}
		}
		if len(lines) != len(run.want) {
			t.Errorf("%d lines, want %d:\n%s", len(lines), len(run.want), text)
			continue
		}
		for i, line := range lines {
			if !strings.HasPrefix(line, run.want[i]) {
				t.Errorf("line %d is %q, want it to start %q", i, line, run.want[i])
			}
		}
	}
}

// A path and a comment may be longer than oneLine keeps, and a path that was
// cut names nothing.
func TestGraphTools_PrintLongTextWhole(t *testing.T) {
	path := strings.Repeat("très/", 100) + "a.go"
	comment := strings.Repeat("é", 400)
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.data(graphRoute(codeRepoWeaverID, "search"),
		gSearch([]map[string]any{gGrouped(gNode("a()", path, 3), "g", comment)}, nil))
	text, _ := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"a"}})
	wantContains(t, text, path+":3", "  "+comment+"\n")
}

// searchOf is n nodes named after prefix, each with a comment of 400
// characters, and a link from each to the next.
func searchOf(prefix string, n int) map[string]any {
	var nodes, links []map[string]any
	for i := 0; i < n; i++ {
		nodes = append(nodes, gGrouped(gNode(fmt.Sprintf("%s.function%03d()", prefix, i), "internal/some/deep/package/file.go", i+1),
			prefix+".Group", strings.Repeat("c", 400)))
		if i > 0 {
			links = append(links, gLink(i-1, i, "calls", false))
		}
	}
	return gSearch(nodes, links)
}

// nodeLines counts the node lines of one question's nodes; a link's line has
// no path.
func nodeLines(text, prefix string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, prefix+".function") && strings.Contains(line, "  internal/") {
			n++
		}
	}
	return n
}

func wantUnderLimit(t *testing.T, text string, isErr bool) {
	t.Helper()
	if isErr {
		t.Fatalf("error result: %s", clip(text))
	}
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if strings.Contains(text, "(more was left out)") {
		t.Errorf("the trailer was cut:\n%s", clip(text))
	}
}

// callIn finds the first call of a tool a result prints and decodes it.
func callIn(t *testing.T, text, tool string) map[string]any {
	t.Helper()
	at := strings.Index(text, tool+" {")
	if at < 0 {
		t.Fatalf("no call of %s in:\n%s", tool, clip(text))
	}
	line, _, _ := strings.Cut(text[at+len(tool)+1:], "\n")
	var args map[string]any
	if err := json.Unmarshal([]byte(line), &args); err != nil {
		t.Fatalf("the call %q does not parse: %v", line, err)
	}
	return args
}

// trailerOf is what a result says it left out.
func trailerOf(t *testing.T, text string) string {
	t.Helper()
	at := strings.Index(text, "Left out to keep this result readable:")
	if at < 0 {
		t.Fatalf("nothing is named as left out:\n%s", clip(text))
	}
	return text[at:]
}

func TestSearchGraph_StaysUnderTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	answers := map[string]any{"large": searchOf("Large", 100), "small": searchOf("Small", 3)}
	var six []string
	for i := 0; i < 6; i++ {
		q := fmt.Sprintf("q%d", i)
		six = append(six, q)
		answers[q] = searchOf(strings.ToUpper(q), 100)
	}
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", answers)
	ask := func(t *testing.T, questions ...string) (string, bool) {
		return runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": questions, "max_nodes": 100})
	}

	t.Run("comments are dropped before any node", func(t *testing.T) {
		text, isErr := ask(t, "large")
		wantUnderLimit(t, text, isErr)
		if n := nodeLines(text, "Large"); n != 100 {
			t.Errorf("%d of 100 nodes are printed", n)
		}
		n := strings.Count(text, "  "+strings.Repeat("c", 400)+"\n")
		if n == 0 || n >= 100 {
			t.Errorf("%d comments printed: the room left is for some of them", n)
		}
		if got := strings.Count(text, " -calls-> "); got != 99 {
			t.Errorf("%d of 99 links printed: links are kept before comments", got)
		}
		wantContains(t, trailerOf(t, text), fmt.Sprintf("%d comments", 100-n))
		// The first comments, those of the best matches.
		wantContains(t, text, "Large.function000()  internal/some/deep/package/file.go:1  (group Large.Group)\n  ccc")
	})
	for name, order := range map[string][]string{"large then small": {"large", "small"}, "small then large": {"small", "large"}} {
		t.Run(name, func(t *testing.T) {
			text, isErr := ask(t, order...)
			wantUnderLimit(t, text, isErr)
			if l, s := nodeLines(text, "Large"), nodeLines(text, "Small"); l != 100 || s != 3 {
				t.Errorf("%d large and %d small nodes, want 100 and 3", l, s)
			}
			// The small question keeps its comments and links.
			for i := 0; i < 3; i++ {
				wantContains(t, text, fmt.Sprintf("Small.function%03d()  internal/some/deep/package/file.go:%d  (group Small.Group)\n  ccc", i, i+1))
			}
			wantContains(t, text, "Small.function001() -calls-> Small.function002()")
			// The call for what was cut asks the cut question alone.
			call := callIn(t, text, "search_graph")
			if got := fmt.Sprint(call["questions"]); got != "[large]" || call["repository"] != "shop" || call["max_nodes"] != float64(100) {
				t.Errorf("the call is %v", call)
			}
		})
	}
	t.Run("questions that do not fit are asked for alone", func(t *testing.T) {
		text, isErr := ask(t, six...)
		wantUnderLimit(t, text, isErr)
		for _, q := range six {
			p := strings.ToUpper(q)
			wantContains(t, text, "## "+q+"\n"+p+".function000()")
			if n := nodeLines(text, p); n < 30 || n >= 100 {
				t.Errorf("%s: %d nodes, want an even share of the room", q, n)
			}
		}
		if strings.Contains(text, "  ccc") {
			t.Errorf("comments are printed while nodes are left out")
		}
		shown := 0
		for _, q := range six {
			shown += nodeLines(text, strings.ToUpper(q))
		}
		// Many of them matched no word of the question: a link led to them.
		wantContains(t, trailerOf(t, text), fmt.Sprintf("%d functions, types and files, ", 600-shown))
		call := callIn(t, text, "search_graph")
		if fmt.Sprint(call["questions"]) != "[q0]" {
			t.Errorf("the call is %v", call)
		}
		trailer := trailerOf(t, text)
		for _, q := range six[1:] {
			if !strings.Contains(trailer, q) {
				t.Errorf("%s is not named as cut:\n%s", q, trailer)
			}
		}
		// The call passes the tool's own checks and gives every node.
		again, isErr := runTool(t, handleSearchGraph, call)
		wantUnderLimit(t, again, isErr)
		if n := nodeLines(again, "Q0"); n != 100 {
			t.Errorf("the call for the rest prints %d of 100 nodes", n)
		}
	})
}

func TestFindGraphPaths_StaysUnderTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	dir := strings.Repeat("some/deep/package/", 10)
	api.on(graphRoute(codeRepoWeaverID, "paths"), func(w http.ResponseWriter, r *http.Request) {
		to := r.URL.Query().Get("to")
		var nodes []map[string]any
		var routes []map[string]any
		for route := 0; route < 3; route++ {
			var places []int
			var links []map[string]any
			for step := 0; step < 9; step++ {
				if step > 0 {
					links = append(links, gLink(len(nodes)-1, len(nodes), "calls", false))
				}
				places = append(places, len(nodes))
				nodes = append(nodes, gNode(fmt.Sprintf("%s.r%d.step%d()", to, route, step), dir+"file.go", step+1))
			}
			routes = append(routes, gRoute(places, links...))
		}
		writeAPIData(w, gPaths(nodes, []int{0}, []int{8}, routes...), nil)
	})
	var pairs []any
	for i := 0; i < 20; i++ {
		pairs = append(pairs, map[string]any{"from": "a", "to": fmt.Sprintf("T%02d", i)})
	}
	text, isErr := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": pairs})
	wantUnderLimit(t, text, isErr)
	printed := 0
	for i := 0; i < 20; i++ {
		name := fmt.Sprintf("T%02d", i)
		if strings.Contains(text, "## a to "+name+"\n") {
			printed++
			// A pair that is printed has a whole route.
			wantContains(t, text, name+".r0.step8()")
		}
	}
	if printed < 10 || printed == 20 {
		t.Fatalf("%d pairs printed; the test wants some left out", printed)
	}
	if strings.Contains(text, ".r1.step0()") {
		t.Errorf("a second route is printed while a pair has none")
	}
	call := callIn(t, text, "find_graph_paths")
	if call["repository"] != "shop" {
		t.Errorf("the call is %v", call)
	}
	rest := call["paths"].([]any)
	if first := rest[0].(map[string]any); first["to"] != fmt.Sprintf("T%02d", printed) {
		t.Errorf("the call starts at %v, want the first pair not printed, T%02d", first, printed)
	}
	again, isErr := runTool(t, handleFindGraphPaths, call)
	wantUnderLimit(t, again, isErr)
	wantContains(t, again, fmt.Sprintf("T%02d.r0.step8()", printed))

	// The routes that were cut of a printed pair are asked for with it alone.
	wantContains(t, trailerOf(t, text), `find_graph_paths {"paths":[{"from":"a","to":"T00"}],"repository":"shop"}`)

	// One pair gets all three routes.
	text, isErr = runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": pairs[:1]})
	wantUnderLimit(t, text, isErr)
	wantContains(t, text, "Route 3\n", "T00.r2.step8()")
}

func TestGetGraph_StaysUnderTheLimit(t *testing.T) {
	t.Run("a group of 485 members ends with the call for the rest", func(t *testing.T) {
		api := newFakeAPI(t)
		serveGraphRepos(api)
		serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
			"Big": gGroup("Big", "pkg", 485, manyMembers(485), false),
		})
		text, isErr := runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"Big"}})
		wantUnderLimit(t, text, isErr)
		call := callIn(t, text, "get_graph")
		offset, _ := call["offset"].(float64)
		if fmt.Sprint(call["repositories"], call["groups"]) != "[shop] [Big]" || offset <= 0 || offset >= 485 {
			t.Fatalf("the call is %v", call)
		}
		again, isErr := runTool(t, handleGetGraph, call)
		wantUnderLimit(t, again, isErr)
		both := text + again
		for i := 0; i < 485; i++ {
			if n := strings.Count(both, fmt.Sprintf("Service.memberWithALongName%04d()", i)); n != 1 {
				t.Fatalf("member %d is printed %d times over the two answers", i, n)
			}
		}
		if strings.Contains(again, "get_graph {") {
			t.Errorf("the second answer holds the rest:\n%s", clip(again))
		}
	})
	t.Run("following the calls from an offset prints every later member once", func(t *testing.T) {
		api := newFakeAPI(t)
		serveGraphRepos(api)
		serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
			"Big": gGroup("Big", "pkg", 1000, manyMembers(1000), false),
		})
		all := ""
		args := map[string]any{"repositories": []string{"shop"}, "groups": []string{"Big"}, "offset": 100}
		for calls := 1; ; calls++ {
			text, isErr := runTool(t, handleGetGraph, args)
			wantUnderLimit(t, text, isErr)
			all += text
			if !strings.Contains(text, "get_graph {") {
				break
			}
			if calls == 5 {
				t.Fatalf("the calls do not end:\n%s", clip(text))
			}
			args = callIn(t, text, "get_graph")
		}
		for i := 0; i < 1000; i++ {
			want := 1
			if i < 100 {
				want = 0
			}
			if n := strings.Count(all, fmt.Sprintf("Service.memberWithALongName%04d()", i)); n != want {
				t.Fatalf("member %d is printed %d times over the answers, want %d", i, n, want)
			}
		}
	})
	for name, order := range map[string][]string{"large then small": {"Big", "Little"}, "small then large": {"Little", "Big"}} {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveGraphRepos(api)
			serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
				"Big":    gGroup("Big", "pkg", 800, manyMembers(800), false),
				"Little": gGroup("Little", "pkg", 2, []map[string]any{gNode("x()", "x.go", 1), gNode("y()", "y.go", 2)}, false),
			})
			text, isErr := runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": order})
			wantUnderLimit(t, text, isErr)
			wantContains(t, text, "## Little · pkg (2)\nx()  x.go:1\ny()  y.go:2\n", "## Big · pkg (800)\n")
			call := callIn(t, text, "get_graph")
			if fmt.Sprint(call["groups"]) != "[Big]" || call["offset"] == nil {
				t.Errorf("the call is %v", call)
			}
			again, isErr := runTool(t, handleGetGraph, call)
			wantUnderLimit(t, again, isErr)
		})
	}
	t.Run("several large groups each name their rest", func(t *testing.T) {
		api := newFakeAPI(t)
		serveGraphRepos(api)
		serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
			"A": gGroup("A", "pkg", 600, manyMembers(600), false),
			"B": gGroup("B", "pkg", 600, manyMembers(600), false),
			"C": gGroup("C", "pkg", 600, manyMembers(600), false),
		})
		text, isErr := runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"A", "B", "C"}})
		wantUnderLimit(t, text, isErr)
		call := callIn(t, text, "get_graph")
		if fmt.Sprint(call["groups"]) != "[A]" {
			t.Errorf("the call is %v", call)
		}
		wantContains(t, trailerOf(t, text), "B (offset ", "C (offset ")
	})
	t.Run("twenty repositories", func(t *testing.T) {
		api := newFakeAPI(t)
		var repos []map[string]any
		var names []string
		long := strings.Repeat("Name", 20)
		var most []map[string]any
		for i := 0; i < 20; i++ {
			most = append(most, gGrouped(gNode(fmt.Sprintf("%s%d()", long, i), "internal/some/deep/package/file.go", i+1), "g", ""))
		}
		for i := 0; i < 20; i++ {
			name := fmt.Sprintf("repo%02d", i)
			id := fmt.Sprintf("c0de0000-0000-0000-0000-0000000001%02d", i)
			names = append(names, name)
			repos = append(repos, map[string]any{"id": id, "name": name, "full_name": "acme/" + name, "url": "u"})
			var groups []map[string]any
			for g := 0; g < 60; g++ {
				groups = append(groups, gSized(fmt.Sprintf("%s%d", long, g), "pkg", 60-g, long, long, long))
			}
			api.data(graphRoute(id, ""), gOutline(gCounts(1000, 2000, 3000, 4000, 5, 60), groups, most, false))
		}
		api.data("GET /api/v1/repositories", repos)
		text, isErr := runTool(t, handleGetGraph, map[string]any{"repositories": names})
		wantUnderLimit(t, text, isErr)
		for _, name := range names {
			wantContains(t, text, "# acme/"+name+", code graph at")
		}
		if n := strings.Count(text, "\n"+long+"0 · pkg  60"); n != 20 {
			t.Errorf("%d repositories have their largest group, want 20", n)
		}
		if n := strings.Count(text, "6,000 nodes: 1,000 files, 2,000 functions, 3,000 other definitions. 4,000 links, 5 of them guesses. 60 groups."); n != 20 {
			t.Errorf("%d counts lines, want 20", n)
		}
		trailer := trailerOf(t, text)
		for _, name := range names[1:] {
			wantContains(t, trailer, name)
		}
		call := callIn(t, trailer, "get_graph")
		if fmt.Sprint(call["repositories"]) != "[repo00]" {
			t.Errorf("the call is %v", call)
		}
		again, isErr := runTool(t, handleGetGraph, call)
		wantUnderLimit(t, again, isErr)
		if n := strings.Count(again, "\n"+long); n != 60 {
			t.Errorf("%d lines of groups and most linked, want 40 and 20", n)
		}
	})
}

// Nothing a result had to say may be missing without a line that says so and
// the call that returns it. The tests below are about results too small for
// what they have to say.

// wantWhole checks a result's size, whether or not anything answered.
func wantWhole(t *testing.T, text string) {
	t.Helper()
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if strings.Contains(text, "(more was left out)") {
		t.Errorf("the trailer was cut:\n%s", clip(text))
	}
}

// followRest runs a tool, then every "call that returns the rest" its results
// print, and returns all the results.
func followRest(t *testing.T, tool server.ToolHandlerFunc, name string, args map[string]any) []string {
	t.Helper()
	var results []string
	for {
		text, _ := runTool(t, tool, args)
		wantWhole(t, text)
		results = append(results, text)
		at := strings.Index(text, "the call that returns the rest: "+name+" ")
		if at < 0 {
			return results
		}
		if len(results) == 10 {
			t.Fatalf("the calls do not end:\n%s", clip(text))
		}
		args = callIn(t, text[at:], name)
	}
}

// wantNoBareHeading checks that every heading has something under it.
func wantNoBareHeading(t *testing.T, text string) {
	t.Helper()
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "## ") && (i+1 >= len(lines) || lines[i+1] == "") {
			t.Errorf("a bare heading: %.80q", line)
		}
	}
}

// ambiguousName is the reason a name that fits ten long paths gives, about
// 2,700 bytes.
func ambiguousName(name string) string {
	candidates := make([]string, 10)
	for i := range candidates {
		candidates[i] = fmt.Sprintf("%s %s/c%d.go:%d", name, strings.Repeat("d", 250), i, i+1)
	}
	return name + " fits too many things in the code graph. Some of them: " + strings.Join(candidates, ", ")
}

func gAmbiguous(message string) graphFails {
	return graphFails{http.StatusConflict, "code_graph_name_ambiguous", message + ": conflict"}
}

func TestFindGraphPaths_EveryReasonIsSaidOverTheCalls(t *testing.T) {
	for name, routed := range map[string]bool{"twenty ambiguous names": false, "a pair with a route last": true} {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveGraphRepos(api)
			api.data(graphRoute(codeRepoWeaverID, ""), sampleOutline())
			api.on(graphRoute(codeRepoWeaverID, "paths"), func(w http.ResponseWriter, r *http.Request) {
				if to := r.URL.Query().Get("to"); to != "routed" {
					gAmbiguous(ambiguousName(to)).write(w)
					return
				}
				writeAPIData(w, gPaths([]map[string]any{gNode("a", "a.go", 1), gNode("b", "b.go", 1)}, []int{0}, []int{1},
					gRoute([]int{0, 1}, gLink(0, 1, "calls", false))), nil)
			})
			var pairs []any
			var names []string
			for i := 0; i < 20; i++ {
				to := fmt.Sprintf("T%02d", i)
				if routed && i == 19 {
					to = "routed"
				} else {
					names = append(names, to)
				}
				pairs = append(pairs, map[string]any{"from": "a", "to": to})
			}
			results := followRest(t, handleFindGraphPaths, "find_graph_paths", map[string]any{"repository": "shop", "paths": pairs})
			if len(results) < 2 {
				t.Errorf("the test wants more than one result can hold, got %d", len(results))
			}
			all := strings.Join(results, "\n")
			for _, to := range names {
				if h, r := strings.Count(all, "## a to "+to+"\n"), strings.Count(all, "FAILED: "+ambiguousName(to)+"\n"); h != 1 || r != 1 {
					t.Errorf("%s: %d headings and %d reasons over the calls, want one of each", to, h, r)
				}
			}
			for _, text := range results {
				wantNoBareHeading(t, text)
			}
			if routed {
				if n := strings.Count(all, "## a to routed\nRoute 1\n"); n != 1 {
					t.Errorf("the pair with a route is printed %d times", n)
				}
			}
		})
	}
}

func TestGetGraph_EveryGroupsReasonIsSaidOverTheCalls(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	groups := []string{"good"}
	answers := map[string]any{"good": gGroup("good", "pkg", 2, []map[string]any{gNode("x()", "x.go", 1), gNode("y()", "y.go", 2)}, false)}
	for i := 0; i < 19; i++ {
		g := fmt.Sprintf("G%02d", i)
		groups = append(groups, g)
		answers[g] = gAmbiguous(ambiguousName(g))
	}
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", answers)
	api.data(graphRoute(codeRepoWeaverID, ""), sampleOutline())
	results := followRest(t, handleGetGraph, "get_graph", map[string]any{"repositories": []string{"shop"}, "groups": groups})
	if len(results) < 2 {
		t.Errorf("the test wants more than one result can hold, got %d", len(results))
	}
	all := strings.Join(results, "\n")
	for _, g := range groups[1:] {
		if h, r := strings.Count(all, "## "+g+"\n"), strings.Count(all, "FAILED: "+ambiguousName(g)+"\n"); h != 1 || r != 1 {
			t.Errorf("%s: %d headings and %d reasons over the calls, want one of each", g, h, r)
		}
	}
	if n := strings.Count(all, "## good · pkg (2)\nx()  x.go:1\ny()  y.go:2\n"); n != 1 {
		t.Errorf("the good group is printed %d times", n)
	}
	for _, text := range results {
		wantNoBareHeading(t, text)
	}
}

// headings are a result's heading lines.
func headings(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "## ") {
			out = append(out, line)
		}
	}
	return out
}

func TestSearchGraph_LongQuestionsCrowdNothingOut(t *testing.T) {
	// The longest heading: "## ", 200 bytes of the question and "…".
	const longest = 3 + 200 + len("…")
	wantCutHeadings := func(t *testing.T, text string, n int) {
		t.Helper()
		got := headings(text)
		if len(got) != n {
			t.Errorf("%d headings, want %d", len(got), n)
		}
		for _, h := range got {
			if len(h) > longest || !strings.HasSuffix(h, "…") || !utf8.ValidString(h) {
				t.Errorf("a heading of %d bytes: %.80q", len(h), h)
			}
		}
	}
	t.Run("one question of 45,000 characters", func(t *testing.T) {
		api := newFakeAPI(t)
		serveGraphRepos(api)
		api.on(graphRoute(codeRepoWeaverID, "search"), func(w http.ResponseWriter, _ *http.Request) { gBadQuery.write(w) })
		text, _ := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{strings.Repeat("x", 45000)}})
		wantWhole(t, text)
		wantContains(t, text, "FAILED: Give a question or a name of at most 500 characters.\n")
		wantCutHeadings(t, text, 1)
	})
	t.Run("twenty questions whose words are all unknown", func(t *testing.T) {
		api := newFakeAPI(t)
		serveGraphRepos(api)
		api.on(graphRoute(codeRepoWeaverID, "search"), func(w http.ResponseWriter, r *http.Request) {
			writeAPIData(w, gSearch(nil, nil, strings.Fields(r.URL.Query().Get("q"))...), nil)
		})
		var questions []string
		for i := 0; i < 20; i++ {
			questions = append(questions, fmt.Sprintf("q%02d %s", i, strings.Repeat("я", 496)))
		}
		text, isErr := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": questions})
		wantUnderLimit(t, text, isErr)
		wantCutHeadings(t, text, 20)
		for i := 0; i < 20; i++ {
			wantContains(t, text, fmt.Sprintf("Not in this graph: q%02d", i))
		}
		if n := strings.Count(text, "Try other words.\n"); n != 20 {
			t.Errorf("%d last lines, want 20", n)
		}
		// A last line repeats the question's words, so it is bounded as a
		// heading is: unbounded, twenty of them could fill a result.
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "Not in this graph: ") && len(line) > 300 {
				t.Errorf("a last line of %d bytes", len(line))
				break
			}
		}
	})
}

// A repository that stops half-way through a result that is otherwise full
// still says why, and what it did not answer.
func TestGraphTools_AStopIsSaidInAFullResult(t *testing.T) {
	// Names long enough to make the note longer than what sharing leaves over.
	long := make([]string, 4)
	for i := range long {
		long[i] = fmt.Sprintf("s%d-%s", i, strings.Repeat("n", 190))
	}
	note := func(label func(string) string) string {
		return "acme/shop: The code graph is being built. Try again in a minute. Use search_code until then.\nNot answered: " +
			label(long[0]) + ", " + label(long[1]) + ", " + label(long[2]) + " and 1 more.\n\n"
	}
	same := func(s string) string { return s }
	wantNote := func(t *testing.T, text string, isErr bool, want string) {
		t.Helper()
		wantUnderLimit(t, text, isErr)
		trailerOf(t, text) // the result is full
		wantContains(t, text, want)
	}

	t.Run("search_graph", func(t *testing.T) {
		api := newFakeAPI(t)
		serveGraphRepos(api)
		answers := map[string]any{long[0]: gNotReady}
		var questions []string
		for i := 0; i < 6; i++ {
			q := fmt.Sprintf("q%d", i)
			questions = append(questions, q)
			answers[q] = searchOf(strings.ToUpper(q), 100)
		}
		serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", answers)
		text, isErr := runTool(t, handleSearchGraph, map[string]any{
			"repository": "shop", "questions": append(questions, long...), "max_nodes": 100})
		wantNote(t, text, isErr, note(same))
	})
	t.Run("find_graph_paths", func(t *testing.T) {
		// What is left over after sharing depends on the routes' size, so
		// several sizes are tried.
		for pad := 0; pad <= 1200; pad += 100 {
			api := newFakeAPI(t)
			serveGraphRepos(api)
			dir := strings.Repeat("d", 600+pad)
			api.on(graphRoute(codeRepoWeaverID, "paths"), func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("to") == long[0] {
					gNotReady.write(w)
					return
				}
				nodes := []map[string]any{gNode("a", dir, 1), gNode("b", dir, 1)}
				route := gRoute([]int{0, 1}, gLink(0, 1, "calls", false))
				writeAPIData(w, gPaths(nodes, []int{0}, []int{1}, route, route, route), nil)
			})
			var pairs []any
			for i := 0; i < 16; i++ {
				pairs = append(pairs, map[string]any{"from": "a", "to": fmt.Sprintf("T%02d", i)})
			}
			for _, to := range long {
				pairs = append(pairs, map[string]any{"from": "a", "to": to})
			}
			text, isErr := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": pairs})
			wantNote(t, text, isErr, note(func(s string) string { return "a to " + s }))
			if t.Failed() {
				t.Fatalf("at pad %d", pad)
			}
		}
	})
	t.Run("get_graph", func(t *testing.T) {
		api := newFakeAPI(t)
		serveGraphRepos(api)
		serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
			"Big": gGroup("Big", "pkg", 600, manyMembers(600), false), long[0]: gNotReady,
		})
		text, isErr := runTool(t, handleGetGraph, map[string]any{
			"repositories": []string{"shop"}, "groups": append([]string{"Big"}, long...)})
		wantNote(t, text, isErr, note(same))
	})
}

// Headings repeat what the caller gave, so long names could take the whole
// result, the note's room with it.
func TestGraphTools_AStopIsSaidUnderLongNames(t *testing.T) {
	var names []string
	for i := 0; i < 16; i++ {
		names = append(names, fmt.Sprintf("t%02d-%s", i, strings.Repeat("n", 3000)))
	}
	const note = "acme/shop: The code graph is being built. Try again in a minute. Use search_code until then.\nNot answered: "
	names = append(names, "stop")
	for _, run := range []struct {
		name, route, param string
		tool               server.ToolHandlerFunc
		answer             any
		args               func() map[string]any
	}{
		{"search_graph", "search", "q", handleSearchGraph, gSearch(nil, nil), func() map[string]any {
			return map[string]any{"repository": "shop", "questions": names}
		}},
		{"find_graph_paths", "paths", "to", handleFindGraphPaths,
			gPaths([]map[string]any{gNode("a", "a.go", 1), gNode("b", "b.go", 1)}, []int{0}, []int{1}), func() map[string]any {
				var pairs []any
				for _, n := range names {
					pairs = append(pairs, map[string]any{"from": "a", "to": n})
				}
				return map[string]any{"repository": "shop", "paths": pairs}
			}},
		{"get_graph", "group", "name", handleGetGraph, gBadQuery, func() map[string]any {
			return map[string]any{"repositories": []string{"shop"}, "groups": names}
		}},
	} {
		t.Run(run.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveGraphRepos(api)
			api.on(graphRoute(codeRepoWeaverID, run.route), func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get(run.param) == "stop" {
					gNotReady.write(w)
					return
				}
				if f, ok := run.answer.(graphFails); ok {
					f.write(w)
					return
				}
				writeAPIData(w, run.answer, nil)
			})
			text, _ := runTool(t, run.tool, run.args())
			wantWhole(t, text)
			unanswered := "stop"
			if run.route == "paths" {
				unanswered = "a to stop"
			}
			wantContains(t, text, note+unanswered+".\n\n")
		})
	}
}

// One failure asked alone is printed as far as a result can hold it: asking
// again would not end.
func TestGraphTools_AFailureLongerThanAResultIsCut(t *testing.T) {
	message := "new fits too many things in the code graph. Some of them: " + strings.Repeat("ü", 30000)
	for _, run := range []struct {
		name, route string
		tool        server.ToolHandlerFunc
		args        map[string]any
	}{
		{"find_graph_paths", "paths", handleFindGraphPaths,
			map[string]any{"repository": "shop", "paths": []any{map[string]any{"from": "a", "to": "new"}}}},
		{"get_graph", "group", handleGetGraph,
			map[string]any{"repositories": []string{"shop"}, "groups": []string{"new"}}},
	} {
		t.Run(run.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveGraphRepos(api)
			api.data(graphRoute(codeRepoWeaverID, ""), sampleOutline())
			api.on(graphRoute(codeRepoWeaverID, run.route), func(w http.ResponseWriter, _ *http.Request) {
				gAmbiguous(message).write(w)
			})
			text, _ := runTool(t, run.tool, run.args)
			wantWhole(t, text)
			_, reason, found := strings.Cut(text, "\nFAILED: ")
			if !found {
				t.Fatalf("no reason:\n%s", clip(text))
			}
			reason, _, _ = strings.Cut(reason, "\n")
			kept, cut := strings.CutSuffix(reason, "…")
			if !cut || !strings.HasPrefix(message, kept) || !utf8.ValidString(kept) || len(kept) < 7999 || len(kept) > 8000 {
				t.Errorf("%d bytes of the reason, cut %v", len(kept), cut)
			}
			if strings.Contains(text, run.name+" {") || strings.Contains(text, "Left out") {
				t.Errorf("asking again would give the same:\n%s", clip(text))
			}
		})
	}
}

func TestGraphTools_ANameTooLongDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.on(graphRoute(codeRepoWeaverID, "paths"), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("to") == "long" {
			gBadQuery.write(w)
			return
		}
		writeAPIData(w, gPaths([]map[string]any{gNode("a", "a.go", 1), gNode("b", "b.go", 1)}, []int{0}, []int{1}), nil)
	})
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "group"), "name", map[string]any{
		"long": gBadQuery,
		"good": gGroup("good", "pkg", 1, []map[string]any{gNode("a()", "a.go", 1)}, false),
	})
	text, _ := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{
		map[string]any{"from": "a", "to": "long"}, map[string]any{"from": "a", "to": "b"},
	}})
	wantContains(t, text, "## a to long\nFAILED: Give a question or a name of at most 500 characters.\n\n", "## a to b\nNo route")
	text, _ = runTool(t, handleGetGraph, map[string]any{"repositories": []string{"shop"}, "groups": []string{"long", "good"}})
	wantContains(t, text, "## long\nFAILED: Give a question or a name of at most 500 characters.\n\n", "## good · pkg (1)\na()  a.go:1\n")
}

// longFits answers every pair with a first name that fits ten paths of dir
// bytes, and three routes of nine steps.
func longFits(api *fakeAPI, fitDir, stepDir int) {
	api.on(graphRoute(codeRepoWeaverID, "paths"), func(w http.ResponseWriter, r *http.Request) {
		to := r.URL.Query().Get("to")
		var nodes []map[string]any
		var from []int
		for i := 0; i < 10; i++ {
			from = append(from, i)
			nodes = append(nodes, gNode(fmt.Sprintf("fit%d", i), strings.Repeat("f", fitDir), i+1))
		}
		var routes []map[string]any
		for route := 0; route < 3; route++ {
			var places []int
			var links []map[string]any
			for step := 0; step < 9; step++ {
				if step > 0 {
					links = append(links, gLink(len(nodes)-1, len(nodes), "calls", false))
				}
				places = append(places, len(nodes))
				nodes = append(nodes, gNode(fmt.Sprintf("%.3s.r%d.step%d()", to, route, step), strings.Repeat("s", stepDir), step+1))
			}
			routes = append(routes, gRoute(places, links...))
		}
		writeAPIData(w, gPaths(nodes, from, []int{len(nodes) - 1}, routes...), nil)
	})
}

func TestFindGraphPaths_NamesACutListOfWhatANameFits(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	longFits(api, 1200, 10)
	var pairs []any
	for i := 0; i < 4; i++ {
		pairs = append(pairs, map[string]any{"from": "a", "to": fmt.Sprintf("T%02d", i)})
	}
	text, isErr := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": pairs})
	wantUnderLimit(t, text, isErr)
	wantContains(t, trailerOf(t, text), "1 list of what a name fits did not fit; ask one pair at a time, starting with: find_graph_paths {")
	call := callIn(t, trailerOf(t, text), "find_graph_paths")
	again, isErr := runTool(t, handleFindGraphPaths, call)
	wantUnderLimit(t, again, isErr)
	wantContains(t, again, "a fits 10: fit0  ")
}

// A call too long to print gives way to the pair's name, said in words: after
// the tool's name it would read as a call that is malformed.
func TestFindGraphPaths_NamesAPairWhoseCallIsTooLong(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	longFits(api, 10, 1200)
	from := strings.Repeat("ж", 400) // 800 bytes: no call that holds it is under 600
	text, isErr := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{
		map[string]any{"from": from, "to": "T00"}, map[string]any{"from": from, "to": "T01"},
	}})
	wantUnderLimit(t, text, isErr)
	trailer := trailerOf(t, text)
	wantContains(t, trailer, "did not fit; ask one pair at a time, starting with: "+strings.Repeat("ж", 100)+"… to T00\n")
	if strings.Contains(trailer, "find_graph_paths "+from[:20]) {
		t.Errorf("the name stands where a call would:\n%s", trailer)
	}
}

// A graph with code may land, or one go, in the middle of a call.
func TestSearchGraph_SaysWhichAnswersHadNoCode(t *testing.T) {
	const none = "There is no code to map in this repository."
	empty := gSearch(nil, nil, "discount")
	empty["files"], empty["files_read"] = 0, 0
	full := gSearch([]map[string]any{gNode("main()", "main.go", 1)}, nil)
	full["commit"] = graphHead
	for name, run := range map[string]struct {
		questions []string
		want      string
	}{
		"code lands": {[]string{"empty", "full"}, graphTop + "\n## empty\n" + none + "\n\n" +
			"## full\n(from the code graph at 283378e)\nmain()  main.go:1\n\n"},
		"code goes": {[]string{"full", "empty"}, strings.Replace(graphTop, "34fe02e", "283378e", 1) + "\n## full\nmain()  main.go:1\n\n" +
			"## empty\n(from the code graph at 34fe02e)\n" + none + "\n\n"},
	} {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveGraphRepos(api)
			serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", map[string]any{"empty": empty, "full": full})
			text, isErr := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": run.questions})
			if isErr {
				t.Errorf("error result: %s", text)
			}
			wantText(t, text, run.want)
		})
	}
}

func TestGraphTools_CutTheMirrorsSentinel(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	serveGraph(t, api, graphRoute(codeRepoWeaverID, "search"), "q", map[string]any{
		"a": graphFails{http.StatusServiceUnavailable, "mirror_unavailable",
			"The repository's code is not available yet.: dependency unavailable"},
	})
	text, _ := runTool(t, handleSearchGraph, map[string]any{"repository": "shop", "questions": []string{"a"}})
	wantText(t, text, "acme/shop: The repository's code is not available yet.\nNot answered: a.\n\n")
}

// A pair is not printed only for want of room, so one with nothing to print
// must still say something: otherwise it would be asked for again and again.
func TestFindGraphPaths_ARouteOfNoNodesIsNoRoute(t *testing.T) {
	api := newFakeAPI(t)
	serveGraphRepos(api)
	api.data(graphRoute(codeRepoWeaverID, "paths"),
		gPaths([]map[string]any{gNode("a", "a.go", 1), gNode("b", "b.go", 1)}, []int{0}, []int{1}, gRoute([]int{})))
	text, _ := runTool(t, handleFindGraphPaths, map[string]any{"repository": "shop", "paths": []any{
		map[string]any{"from": "a", "to": "b"},
	}})
	wantContains(t, text, "## a to b\nNo route")
	if strings.Contains(text, "Left out") {
		t.Errorf("nothing was left out:\n%s", text)
	}
}
