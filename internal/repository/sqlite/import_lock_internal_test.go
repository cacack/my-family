package sqlite

import (
	"context"
	"reflect"
	"testing"

	"github.com/cacack/my-family/internal/repository"
)

// unreachableAccounts is an account store any call to which panics.
type unreachableAccounts struct{ repository.AccountStore }

// TestGuardedAccounts_GuardsEveryWrite: while a tree transaction stores,
// every method of repository.AccountStore but its reads answers without
// reaching the store, so a write method added to the interface must be
// guarded in guardedAccounts or listed here as a read (#2196).
func TestGuardedAccounts_GuardsEveryWrite(t *testing.T) {
	reads := map[string]bool{
		"GetTreeSettings": true, "GetUser": true, "GetUserByUsername": true, "MemberRole": true,
		"CountMembers": true, "DisplayNames": true, "GetSession": true, "GetAPIToken": true,
		"ListAPITokens": true, "ListMembers": true, "ListInvites": true, "ListPasswordResets": true,
		"ListAuthAudit": true,
	}
	guarded := reflect.ValueOf(&guardedAccounts{AccountStore: unreachableAccounts{}, lock: &importLock{storing: true}})
	contextType := reflect.TypeFor[context.Context]()
	store := reflect.TypeFor[repository.AccountStore]()
	for i := range store.NumMethod() {
		name := store.Method(i).Name
		if reads[name] {
			continue
		}
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() != nil {
					t.Errorf("%s reached the store during a tree transaction: guard it in guardedAccounts, or list it here as a read", name)
				}
			}()
			method := guarded.MethodByName(name)
			args := make([]reflect.Value, method.Type().NumIn())
			for j := range args {
				switch in := method.Type().In(j); {
				case in == contextType:
					args[j] = reflect.ValueOf(context.Background())
				case in.Kind() == reflect.Pointer:
					args[j] = reflect.New(in.Elem())
				default:
					args[j] = reflect.Zero(in)
				}
			}
			method.Call(args)
		})
	}
}
