// hashx_test.go 覆盖 MD5/SHA-1/SHA-512 已知向量与期望值长度识别。
package hashx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "abc.txt")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写文件失败：%v", err)
	}
	return path
}

// "abc" 的公开测试向量。
const (
	abcMD5    = "900150983cd24fb0d6963f7d28e17f72"
	abcSHA1   = "a9993e364706816aba3e25717850c26c9cd0d89d"
	abcSHA512 = "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a" +
		"2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f"
)

func TestKnownVectors(t *testing.T) {
	path := writeFile(t, "abc")
	cases := []struct {
		algo Algorithm
		want string
	}{
		{MD5, abcMD5},
		{SHA1, abcSHA1},
		{SHA512, abcSHA512},
	}
	for _, tc := range cases {
		got, err := Sum(context.Background(), path, tc.algo)
		if err != nil {
			t.Fatalf("%s 计算失败：%v", tc.algo.Name, err)
		}
		if got != tc.want {
			t.Errorf("%s = %s，期望 %s", tc.algo.Name, got, tc.want)
		}
	}
}

func TestDetectExpectedLengths(t *testing.T) {
	cases := []struct {
		length int
		want   string
		ok     bool
	}{
		{length: 32, want: "MD5", ok: true},
		{length: 40, want: "SHA-1", ok: true},
		{length: 128, want: "SHA-512", ok: true},
		{length: 63, ok: false}, // 128 的常见误粘半截
		{length: 33, ok: false},
		{length: 31, ok: false},
		{length: 0, ok: false},
	}
	for _, tc := range cases {
		expected := strings.Repeat("a", tc.length)
		algo, err := DetectExpected(expected)
		if tc.ok {
			if err != nil {
				t.Errorf("长度 %d 应识别成功：%v", tc.length, err)
				continue
			}
			if algo.Name != tc.want {
				t.Errorf("长度 %d => %s，期望 %s", tc.length, algo.Name, tc.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("长度 %d 应报错，得到 %s", tc.length, algo.Name)
			continue
		}
		if !errors.Is(err, ErrInvalidExpected) {
			t.Errorf("长度 %d 错误应可判定 ErrInvalidExpected，得到 %v", tc.length, err)
		}
	}
}

func TestVerifyMatchAndMismatch(t *testing.T) {
	path := writeFile(t, "abc")

	match, err := Verify(context.Background(), path, strings.ToUpper(abcMD5))
	if err != nil {
		t.Fatalf("Verify 失败：%v", err)
	}
	if !match.Match || match.Algorithm.Name != "MD5" || match.Actual != abcMD5 {
		t.Errorf("应匹配且大小写不敏感：%+v", match)
	}

	mismatch, err := Verify(context.Background(), path, strings.Repeat("0", 40))
	if err != nil {
		t.Fatalf("Verify 失败：%v", err)
	}
	if mismatch.Match || mismatch.Algorithm.Name != "SHA-1" {
		t.Errorf("应不匹配：%+v", mismatch)
	}
}

func TestVerifyInvalidExpected(t *testing.T) {
	path := writeFile(t, "abc")
	if _, err := Verify(context.Background(), path, "abc"); !errors.Is(err, ErrInvalidExpected) {
		t.Fatalf("应返回 ErrInvalidExpected，得到 %v", err)
	}
}

func TestSumAll(t *testing.T) {
	path := writeFile(t, "abc")
	results, err := SumAll(context.Background(), path)
	if err != nil {
		t.Fatalf("SumAll 失败：%v", err)
	}
	if len(results) != 3 {
		t.Fatalf("results = %d，期望 3", len(results))
	}
	want := map[string]string{"MD5": abcMD5, "SHA-1": abcSHA1, "SHA-512": abcSHA512}
	for _, result := range results {
		if result.Actual != want[result.Algorithm.Name] {
			t.Errorf("%s = %s", result.Algorithm.Name, result.Actual)
		}
	}
}

func TestSumCanceled(t *testing.T) {
	path := writeFile(t, strings.Repeat("x", 1024))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Sum(ctx, path, MD5); !errors.Is(err, context.Canceled) {
		t.Fatalf("应返回 context.Canceled，得到 %v", err)
	}
}

func TestSumMissingFile(t *testing.T) {
	if _, err := Sum(context.Background(), filepath.Join(t.TempDir(), "nope"), MD5); err == nil {
		t.Fatal("文件不存在应报错")
	}
}
