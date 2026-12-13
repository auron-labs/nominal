package zz

import ("os";"testing")

func TestReplay2(t *testing.T) {
	b, _ := os.ReadFile(os.Getenv("CAP2"))
	t.Logf("\n%s", screenAfter(t, b))
}
