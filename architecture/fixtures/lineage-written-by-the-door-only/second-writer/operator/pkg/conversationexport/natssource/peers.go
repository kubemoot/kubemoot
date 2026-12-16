package natssource

import "github.com/kubemoot/kubemoot/operator/pkg/lineage"

func read() {
	records, _ := lineage.KV{Bucket: kv}.Of(ctx, id)
	_ = records
	_ = store.Put(ctx, rec)
}
