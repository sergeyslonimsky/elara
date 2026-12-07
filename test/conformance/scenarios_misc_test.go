package conformance_test

import (
	clientv3 "go.etcd.io/etcd/client/v3"
)

type statusObs struct {
	Err            string `json:"err,omitempty"`
	Version        string `json:"version,omitempty"`
	LeaderIsSelf   bool   `json:"leaderIsSelf"`
	IsLearner      bool   `json:"isLearner"`
	DBSizePositive bool   `json:"dbSizePositive"`
	RaftTermSet    bool   `json:"raftTermSet"`
	Errors         int    `json:"errors"`
}

type memberObs struct {
	Name       string `json:"name"`
	ClientURLs int    `json:"clientUrls"`
	PeerURLs   int    `json:"peerUrls"`
	IsLearner  bool   `json:"isLearner"`
}

type memberListObs struct {
	Err     string      `json:"err,omitempty"`
	Members []memberObs `json:"members,omitempty"`
}

func miscScenarios() []scenario {
	return []scenario{
		{name: "compact", run: func(e *env) {
			e.mustPut("/conf/c/k", "v1") // +1
			e.mustPut("/conf/c/k", "v2") // +2
			e.mustPut("/conf/c/k", "v3") // +3

			_, err := e.cli.Compact(e.ctx, e.rev(100))
			e.record("compact_future", map[string]string{"err": errObs(err)})

			_, err = e.cli.Compact(e.ctx, e.rev(2))
			e.record("compact", map[string]string{"err": errObs(err)})

			_, err = e.cli.Compact(e.ctx, e.rev(2))
			e.record("compact_again", map[string]string{"err": errObs(err)})

			e.get("get_compacted_rev", "/conf/c/k", clientv3.WithRev(e.rev(1)))
			e.get("get_at_compact_rev", "/conf/c/k", clientv3.WithRev(e.rev(2)))
			wch := e.watch(e.ctx, "watch_from_compacted_rev", "/conf/c/k", clientv3.WithRev(e.rev(1)))
			// etcd cancels the watch (the channel closes); otherwise the
			// sentinel ends the read.
			e.sync("watch_from_compacted_rev_events", wch, "/conf/c/k", "DELETE")
		}},
		{name: "maintenance", noAuth: true, run: func(e *env) {
			endpoint := e.cli.Endpoints()[0]

			st, err := e.cli.Status(e.ctx, endpoint)
			if err != nil {
				e.record("status", statusObs{Err: errObs(err)})
			} else {
				e.record("status", statusObs{
					Version:        st.Version,
					LeaderIsSelf:   st.Leader == st.Header.GetMemberId(),
					IsLearner:      st.IsLearner,
					DBSizePositive: st.DbSize > 0,
					RaftTermSet:    st.RaftTerm > 0,
					Errors:         len(st.Errors),
				})
			}

			ml, err := e.cli.MemberList(e.ctx)
			if err != nil {
				e.record("member_list", memberListObs{Err: errObs(err)})
			} else {
				o := memberListObs{}
				for _, m := range ml.Members {
					o.Members = append(o.Members, memberObs{
						Name:       m.GetName(),
						ClientURLs: len(m.GetClientURLs()),
						PeerURLs:   len(m.GetPeerURLs()),
						IsLearner:  m.GetIsLearner(),
					})
				}

				e.record("member_list", o)
			}
		}},
		{name: "auth_api", noAuth: true, run: func(e *env) {
			st, err := e.cli.AuthStatus(e.ctx)
			if err != nil {
				e.record("auth_status", map[string]string{"err": errObs(err)})
			} else {
				e.record("auth_status", map[string]bool{"enabled": st.Enabled})
			}

			_, err = e.cli.UserList(e.ctx)
			e.record("user_list", errObs(err))
		}},
	}
}
