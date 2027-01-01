// Package mockapi is a deterministic upstream API for tests (TST-FR-05).
//
// It serves the part of JSONPlaceholder that the jsonplaceholder sample
// manifest calls, with fixed data, so the end-to-end tests and local
// development run without depending on a public API.
package mockapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Sizes of the fixed data set.
const (
	UserCount     = 10
	PostsPerUser  = 10
	TodosPerUser  = 20
	maxLimitParam = 1000
)

// Address is where a user lives.
type Address struct {
	Street string `json:"street"`
	City   string `json:"city"`
}

// Company is who a user works for.
type Company struct {
	Name string `json:"name"`
}

// User is one entry of /users.
type User struct {
	ID       int     `json:"id"`
	Name     string  `json:"name"`
	Username string  `json:"username"`
	Email    string  `json:"email"`
	Address  Address `json:"address"`
	Company  Company `json:"company"`
}

// Post is one entry of /posts.
type Post struct {
	ID     int    `json:"id"`
	UserID int    `json:"userId"`
	Title  string `json:"title"`
	Body   string `json:"body"`
}

// Todo is one entry of /todos.
type Todo struct {
	ID        int    `json:"id"`
	UserID    int    `json:"userId"`
	Title     string `json:"title"`
	Completed bool   `json:"completed"`
}

// Data is the fixed data set the API serves.
type Data struct {
	Users []User
	Posts []Post
	Todos []Todo
}

var (
	firstNames = []string{"Ada", "Grace", "Alan", "Edsger", "Barbara", "Donald", "Frances", "Ken", "Margaret", "Dennis"}
	lastNames  = []string{"Lovelace", "Hopper", "Turing", "Dijkstra", "Liskov", "Knuth", "Allen", "Thompson", "Hamilton", "Ritchie"}
	cities     = []string{"London", "New York", "Manchester", "Amsterdam", "Boston", "Stanford", "Pittsburgh", "Berkeley", "Cambridge", "Murray Hill"}
	companies  = []string{"Analytical Engines", "Cobol Works", "Bombe Labs", "Semaphore Systems", "Abstract Types", "TeX Press", "Optimizing Compilers", "Unix Tools", "Apollo Software", "C Language Co"}
)

// NewData builds the fixed data set: the same on every call.
func NewData() Data {
	d := Data{
		Users: make([]User, 0, UserCount),
		Posts: make([]Post, 0, UserCount*PostsPerUser),
		Todos: make([]Todo, 0, UserCount*TodosPerUser),
	}
	for i := range UserCount {
		id := i + 1
		username := strings.ToLower(firstNames[i] + "." + lastNames[i])
		d.Users = append(d.Users, User{
			ID:       id,
			Name:     firstNames[i] + " " + lastNames[i],
			Username: username,
			Email:    username + "@example.com",
			Address:  Address{Street: fmt.Sprintf("%d Main Street", id*10), City: cities[i]},
			Company:  Company{Name: companies[i]},
		})
		for p := range PostsPerUser {
			postID := i*PostsPerUser + p + 1
			d.Posts = append(d.Posts, Post{
				ID:     postID,
				UserID: id,
				Title:  fmt.Sprintf("Post %d by %s", postID, firstNames[i]),
				Body:   fmt.Sprintf("Body of post %d.", postID),
			})
		}
		for t := range TodosPerUser {
			todoID := i*TodosPerUser + t + 1
			d.Todos = append(d.Todos, Todo{
				ID:        todoID,
				UserID:    id,
				Title:     fmt.Sprintf("Todo %d of %s", todoID, firstNames[i]),
				Completed: todoID%3 == 0,
			})
		}
	}
	return d
}

// NewHandler serves the data set:
//
//	GET /users             every user
//	GET /users/{id}        one user, 404 if unknown
//	GET /posts?userId=&_limit=
//	GET /todos?userId=&completed=&_limit=
//	GET /credential        digest of the bearer token the request carried
//	GET /healthz           200 "ok"
//
// userId may repeat; an empty filter value means no filter, and an invalid
// one is answered with 400 so a test sees a wrong request instead of data.
func NewHandler(d Data) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /credential", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, receivedCredential(r.Header.Get("Authorization")))
	})
	mux.HandleFunc("GET /users", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, d.Users)
	})
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id < 1 || id > len(d.Users) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "user not found"})
			return
		}
		writeJSON(w, http.StatusOK, d.Users[id-1])
	})
	mux.HandleFunc("GET /posts", func(w http.ResponseWriter, r *http.Request) {
		f, err := parseFilter(r.URL.Query())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, apply(d.Posts, f, func(p Post) (int, *bool) { return p.UserID, nil }))
	})
	mux.HandleFunc("GET /todos", func(w http.ResponseWriter, r *http.Request) {
		f, err := parseFilter(r.URL.Query())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, apply(d.Todos, f, func(t Todo) (int, *bool) { return t.UserID, &t.Completed }))
	})
	return mux
}

type apiError struct {
	Error string `json:"error"`
}

// Credential tells which bearer token a request carried without repeating it:
// SHA256 is the token's hex digest, empty when the request carried none.
type Credential struct {
	SHA256 string `json:"sha256"`
}

func receivedCredential(authorization string) Credential {
	token, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok {
		return Credential{}
	}
	sum := sha256.Sum256([]byte(token))
	return Credential{SHA256: hex.EncodeToString(sum[:])}
}

// filter is the query string of a list request.
type filter struct {
	userIDs   map[int]bool // empty: every user
	completed *bool        // nil: either
	limit     int          // 0: no limit
}

func parseFilter(q url.Values) (filter, error) {
	f := filter{userIDs: map[int]bool{}}
	for _, v := range q["userId"] {
		if v == "" {
			continue
		}
		id, err := strconv.Atoi(v)
		if err != nil {
			return filter{}, fmt.Errorf("userId %q is not a number", v)
		}
		f.userIDs[id] = true
	}
	if v := q.Get("completed"); v != "" {
		completed, err := strconv.ParseBool(v)
		if err != nil {
			return filter{}, fmt.Errorf("completed %q is not true or false", v)
		}
		f.completed = &completed
	}
	if v := q.Get("_limit"); v != "" {
		limit, err := strconv.Atoi(v)
		if err != nil || limit < 1 || limit > maxLimitParam {
			return filter{}, fmt.Errorf("_limit %q is not a number from 1 to %d", v, maxLimitParam)
		}
		f.limit = limit
	}
	return f, nil
}

// apply keeps the items that match f, up to its limit. fields returns an
// item's user and, for items that have one, its completed flag.
func apply[T any](items []T, f filter, fields func(T) (int, *bool)) []T {
	out := make([]T, 0, len(items))
	for _, item := range items {
		if f.limit > 0 && len(out) == f.limit {
			break
		}
		userID, completed := fields(item)
		if len(f.userIDs) > 0 && !f.userIDs[userID] {
			continue
		}
		if f.completed != nil && (completed == nil || *completed != *f.completed) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
