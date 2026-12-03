package client

// SetPushBatch 测试用：改每批推送条数。
func SetPushBatch(n int) func() {
	old := pushBatch
	pushBatch = n
	return func() { pushBatch = old }
}
