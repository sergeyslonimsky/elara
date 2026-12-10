package conformance_test

import (
	clientv3 "go.etcd.io/etcd/client/v3"
)

// nsNamePrefixes are first key segments ADR 0005 lets a namespace carry:
// names that differ only in case, punctuation an older validator refused, a
// space, and non-ASCII letters. To etcd they are plain bytes; Elara must
// route each to its own namespace and still order them as etcd does.
var nsNamePrefixes = []string{
	"/MyApp/", "/myapp/", "/my_app/", "/my.service/", "/a b/", "/ünï/",
}

// nsNameSteps labels each of nsNamePrefixes in step names, which are kept to
// plain identifiers.
var nsNameSteps = []string{"MyApp", "myapp", "my_app", "my_dot_service", "a_space_b", "non_ascii"}

// namespaceNameScenarios pins that names an etcd key segment can hold behave
// as distinct, byte-ordered namespaces on the wire.
func namespaceNameScenarios() []scenario {
	seed := func(e *env) {
		for _, p := range nsNamePrefixes {
			e.mustPut(p+"k1", p+"v1")
			e.mustPut(p+"k2", p+"v2")
		}
	}

	keysOnly := clientv3.WithKeysOnly()

	return []scenario{
		{name: "ns_names_ranges", run: func(e *env) {
			seed(e)

			for i, p := range nsNamePrefixes {
				e.get("prefix_"+nsNameSteps[i], p, clientv3.WithPrefix())
			}

			// Upper case sorts before lower case and "ü" (0xC3…) after "z",
			// so this range holds every name but the non-ASCII one.
			e.get("span_A_to_z", "/A", clientv3.WithRange("/z"), keysOnly)
			e.get("everything", "/", clientv3.WithPrefix(), keysOnly)
			e.get("exact_key_case", "/myapp/k1")
			e.get("missing_other_case", "/MYAPP/k1")
		}},
		{name: "ns_names_delete", run: func(e *env) {
			seed(e)
			e.del("delete_myapp", "/myapp/", clientv3.WithPrefix(), clientv3.WithPrevKV())
			e.get("after_myapp", "/myapp/", clientv3.WithPrefix(), keysOnly)
			e.get("MyApp_untouched", "/MyApp/", clientv3.WithPrefix(), keysOnly)
			e.get("everything_after", "/", clientv3.WithPrefix(), keysOnly)
		}},
		{name: "ns_names_watch", run: func(e *env) {
			mixed := e.watch(e.ctx, "create_MyApp", "/MyApp/", clientv3.WithPrefix())
			lower := e.watch(e.ctx, "create_myapp", "/myapp/", clientv3.WithPrefix())
			seed(e)
			e.mustDelete("/myapp/", clientv3.WithPrefix())
			e.mustDelete("/MyApp/k2")
			// Each watch is read up to its own sentinel's DELETE, so an event
			// leaked from the other-case namespace lands in its record.
			e.sync("events_MyApp", mixed, "/MyApp/~s", "DELETE")
			e.sync("events_myapp", lower, "/myapp/~s", "DELETE")
		}},
	}
}
