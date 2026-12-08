package conformance_test

import (
	"fmt"

	clientv3 "go.etcd.io/etcd/client/v3"
)

// streamKeys is more than one RangeStream chunk: etcd's first chunk holds 10
// keys and the next ones double, so 25 keys take three chunks.
const streamKeys = 25

// kvStreamScenarios compare KV.RangeStream with etcd's: the merged result,
// which must equal a plain Range of the same request, and the way it is cut
// into chunks, with the header, more and count on the last chunk only.
func kvStreamScenarios() []scenario {
	const prefix = "/conf/stream/"

	seed := func(e *env) {
		for i := range streamKeys {
			e.mustPut(fmt.Sprintf("%sk%02d", prefix, i), fmt.Sprintf("v%02d", i))
		}
	}

	p := clientv3.WithPrefix()

	return []scenario{
		{name: "kv_range_stream", run: func(e *env) {
			seed(e)
			e.getStream("prefix", prefix, p)
			e.get("prefix_plain", prefix, p)
			e.getStream("limit_inside_first_chunk", prefix, p, clientv3.WithLimit(4))
			e.getStream("limit_across_chunks", prefix, p, clientv3.WithLimit(15))
			e.getStream("limit_exact", prefix, p, clientv3.WithLimit(streamKeys))
			e.getStream("keys_only", prefix, p, clientv3.WithKeysOnly())
			e.getStream("count_only", prefix, p, clientv3.WithCountOnly())
			e.getStream("from_key", prefix+"k20", clientv3.WithFromKey())
			e.getStream("bounded", prefix+"k03", clientv3.WithRange(prefix+"k17"))
			e.getStream("single_key", prefix+"k07")
			e.getStream("missing_key", prefix+"nope")
			e.getStream("empty_prefix", "/conf/stream-none/", p)
			e.getStream("sort_key_ascend", prefix, p, clientv3.WithSort(clientv3.SortByKey, clientv3.SortAscend))
			e.getStream("sort_descend", prefix, p, clientv3.WithSort(clientv3.SortByKey, clientv3.SortDescend))
			e.getStream("sort_by_mod", prefix, p, clientv3.WithSort(clientv3.SortByModRevision, clientv3.SortAscend))
			e.getStream("revision_filter", prefix, p, clientv3.WithMinModRev(e.rev(3)))
		}},
		{name: "kv_range_stream_revision", run: func(e *env) {
			seed(e)
			e.mustDelete(prefix+"k01", p)
			e.mustPut(prefix+"k05", "changed")
			e.mustPut(prefix+"zz", "new")
			e.getStream("at_seed", prefix, p, clientv3.WithRev(e.rev(streamKeys)))
			e.get("at_seed_plain", prefix, p, clientv3.WithRev(e.rev(streamKeys)))
			e.getStream("current", prefix, p)
			e.getStream("future", prefix, p, clientv3.WithRev(e.rev(1000)))
		}},
	}
}
