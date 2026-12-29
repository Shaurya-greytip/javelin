package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"px0/internal/symbols"
)

func TestJavaDeclarations(t *testing.T) {
	re := symbols.DeclPatterns("find")[".java"]
	for _, l := range []string{
		`    Optional<Integer> find(@Param("employeeId") int employeeId);`,
		`    int find(int id);`,
		`    void find();`,
		`    Map<String, List<Order>> find(`,
		`    <T extends Comparable<T>> List<T> find(T x);`,
		`    default Order[] find() {`,
		`    @Override public java.util.List<Order> find() {`,
		`    @Query("a") Order find(int id);`,
		`    Map.Entry<A, B> find() {`,
		`    public static synchronized long find(int a) throws X {`,
		`    private final Finder find;`,
		`    private Finder find = new Finder();`,
		`public record find(int a) {}`,
		`@interface find {`,
	} {
		if !re.MatchString(l) {
			t.Errorf("not seen as a declaration: %s", l)
		}
	}
	for _, l := range []string{
		`        int id = repo.find(employeeId, date).orElseThrow(() ->`,
		`        return find(id);`,
		`        find(id);`,
		`        return repo.find(id);`,
		`        throw find();`,
		`        else find();`,
		`        return new find(1);`,
		`        Order o = find(1);`,
		`        when(repo.find(anyInt())).thenReturn(x);`,
		`     * Order find(int id) is called`,
		`        if (find(x)) {`,
	} {
		if re.MatchString(l) {
			t.Errorf("taken for a declaration: %s", l)
		}
	}
}

// Jumps must work before the build is loaded, or when it never does.
func TestJavaJumpsWithoutServer(t *testing.T) {
	service := `package a;
@Service
class OrderService {
    private final OrderRepository orders;
    private final ItemRepository items;
    Order load(int id) {
        Order o = orders.findOne(id).orElseThrow(() ->
            new Missing(id));
        items.findOne(id);
        orders
            .findOne(id);
        list.stream().map(orders::findOne);
        check(id);
        this.check(id);
        o.getTotal();
        return o;
    }
    void check(int id) {}
}
`
	root := writeTree(t, map[string]string{
		"app/OrderService.java":     service,
		"app/OrderRepository.java":  "@Repository\ninterface OrderRepository extends JpaRepository<Order, Integer> {\n    @Query(\"x\")\n    Optional<Order> findOne(@Param(\"id\") int id);\n}\n",
		"app/ItemRepository.java":   "interface ItemRepository {\n    Item findOne(int id);\n}\n",
		"app/Order.java":            "@Data\nclass Order {\n    List<Item> total;\n}\n",
		"app/Other.java":            "class Other {\n    void check(int id) {}\n}\n",
		"aaa/OrderRepository.java":  "interface OrderRepository {\n    Order findOne(int id);\n}\n",
		"app/OrderServiceTest.java": "class OrderServiceTest {\n    void t() { when(orders.findOne(1)).thenReturn(null); }\n}\n",
	})
	s := NewServer(NewIndex(root), newLSPManager(root, false))
	s.ix.Build()
	lines := strings.Split(service, "\n")
	for _, c := range []struct {
		line      int
		sym, want string
	}{
		{7, "findOne", "app/OrderRepository.java:4"},
		{9, "findOne", "app/ItemRepository.java:2"},
		{11, "findOne", "app/OrderRepository.java:4"},
		{12, "findOne", "app/OrderRepository.java:4"},
		{13, "check", "app/OrderService.java:18"},
		{14, "check", "app/OrderService.java:18"},
		{15, "getTotal", "app/Order.java:3"}, // from Lombok
		{7, "orders", "app/OrderService.java:4"},
	} {
		w := httptest.NewRecorder()
		q := url.Values{"sym": {c.sym}, "path": {"app/OrderService.java"}, "line": {strconv.Itoa(c.line)}, "col": {strconv.Itoa(strings.Index(lines[c.line-1], c.sym) + 2)}}
		s.handleDef(w, httptest.NewRequest("GET", "/api/def?"+q.Encode(), nil))
		var got struct {
			Defs []struct {
				Path string `json:"path"`
				Line int    `json:"line"`
			} `json:"defs"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Defs) == 0 || got.Defs[0].Path+":"+strconv.Itoa(got.Defs[0].Line) != c.want {
			t.Errorf("line %d %s: got %+v, want %s", c.line, c.sym, got.Defs, c.want)
		}
	}
}
