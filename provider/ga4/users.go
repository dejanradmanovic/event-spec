package ga4

import (
	"container/list"
	"sync"
)

// MaxRememberedUsers is how many users' identify traits the provider keeps. When a new
// user would exceed it, the user identified or seen longest ago is forgotten.
const MaxRememberedUsers = 10_000

// users keeps each identified user's traits, to send as user_properties with the user's
// later events. A user is keyed by user ID, or by anonymous ID when there is none.
type users struct {
	mu    sync.Mutex
	max   int
	order *list.List               // front: most recently used; values are keys
	byKey map[string]*list.Element // key → element
	props map[string]map[string]any
}

func newUsers(limit int) *users {
	return &users{max: limit, order: list.New(), byKey: map[string]*list.Element{}, props: map[string]map[string]any{}}
}

func userKey(userID, anonymousID string) string {
	if userID != "" {
		return "u:" + userID
	}
	if anonymousID != "" {
		return "a:" + anonymousID
	}
	return ""
}

// merge adds traits to the user's, a trait replacing one of the same name.
func (u *users) merge(key string, traits map[string]any) {
	if key == "" || len(traits) == 0 {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	cur := u.props[key]
	next := make(map[string]any, len(cur)+len(traits))
	for k, v := range cur {
		next[k] = v
	}
	for k, v := range traits {
		next[k] = v
	}
	u.props[key] = next
	u.touch(key)
}

// get returns the user's traits, which the caller must not change.
func (u *users) get(key string) map[string]any {
	if key == "" {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	p, ok := u.props[key]
	if ok {
		u.touch(key)
	}
	return p
}

// touch marks key most recently used and forgets the oldest user past max. The caller
// holds u.mu.
func (u *users) touch(key string) {
	if el, ok := u.byKey[key]; ok {
		u.order.MoveToFront(el)
		return
	}
	u.byKey[key] = u.order.PushFront(key)
	for u.order.Len() > u.max {
		oldest := u.order.Back()
		k, _ := oldest.Value.(string)
		u.order.Remove(oldest)
		delete(u.byKey, k)
		delete(u.props, k)
	}
}
