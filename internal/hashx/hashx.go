// Package hashx 提供扩展校验算法（MD5 / SHA-1 / SHA-512）与按长度自动识别期望值。
//
// 主包 VF 只有 SHA-256（SPEC VF）；本包补充另外三种。大文件按块读取并检查 ctx，
// 可通过 Ctrl+C 中断（主进程信号处理会取消 ctx）。
package hashx

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"strings"
)

// 读文件块大小。大文件中断粒度 = 1 MiB。
const readChunkSize = 1 << 20

// Algorithm 是一种校验算法。
type Algorithm struct {
	// Name 是展示名，如 "MD5"。
	Name string
	// HexLen 是十六进制摘要长度（32/40/128）。
	HexLen int
	// newHash 创建哈希实例。
	newHash func() hash.Hash
}

var (
	// MD5 是 MD5 算法。
	MD5 = Algorithm{Name: "MD5", HexLen: 32, newHash: md5.New}
	// SHA1 是 SHA-1 算法。
	SHA1 = Algorithm{Name: "SHA-1", HexLen: 40, newHash: sha1.New}
	// SHA512 是 SHA-512 算法。
	SHA512 = Algorithm{Name: "SHA-512", HexLen: 128, newHash: sha512.New}
)

// All 返回支持的算法（展示顺序固定）。
func All() []Algorithm {
	return []Algorithm{MD5, SHA1, SHA512}
}

// ErrInvalidExpected 表示期望值长度不匹配任何支持的算法。
var ErrInvalidExpected = errors.New("期望值长度无效")

// DetectExpected 按十六进制长度识别算法：
// 32→MD5、40→SHA-1、128→SHA-512；其它长度（如 63/33/0）返回错误。
func DetectExpected(expected string) (Algorithm, error) {
	trimmed := strings.TrimSpace(expected)
	switch len(trimmed) {
	case MD5.HexLen:
		return MD5, nil
	case SHA1.HexLen:
		return SHA1, nil
	case SHA512.HexLen:
		return SHA512, nil
	default:
		return Algorithm{}, fmt.Errorf("%w：期望值长度为 %d，必须是 32（MD5）/40（SHA-1）/128（SHA-512）",
			ErrInvalidExpected, len(trimmed))
	}
}

// Sum 计算文件的摘要（小写十六进制）。
//
// 每读取 readChunkSize 检查一次 ctx，大文件可中断；ctx 取消返回 ctx.Err()。
func Sum(ctx context.Context, path string, algo Algorithm) (string, error) {
	if algo.newHash == nil {
		return "", fmt.Errorf("未知算法：%s", algo.Name)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("打开文件失败：%w", err)
	}
	defer func() { _ = file.Close() }()

	hasher := algo.newHash()
	buffer := make([]byte, readChunkSize)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, readErr := file.Read(buffer)
		if n > 0 {
			if _, err := hasher.Write(buffer[:n]); err != nil {
				return "", fmt.Errorf("计算摘要失败：%w", err)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", fmt.Errorf("读取文件失败：%w", readErr)
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// SumAll 依次计算三种算法，返回按 All 顺序的结果。
func SumAll(ctx context.Context, path string) ([]Result, error) {
	results := make([]Result, 0, len(All()))
	for _, algo := range All() {
		actual, err := Sum(ctx, path, algo)
		if err != nil {
			return nil, err
		}
		results = append(results, Result{Algorithm: algo, Actual: actual})
	}
	return results, nil
}

// Result 是一次校验的结果。
type Result struct {
	Algorithm Algorithm
	Expected  string
	Actual    string
	// Match 仅当提供了期望值时有效。
	Match bool
}

// Verify 按 expected 的长度识别算法并校验；expected 为空返回 ErrInvalidExpected。
func Verify(ctx context.Context, path, expected string) (Result, error) {
	algo, err := DetectExpected(expected)
	if err != nil {
		return Result{}, err
	}
	actual, err := Sum(ctx, path, algo)
	if err != nil {
		return Result{}, err
	}
	normalizedExpected := strings.ToLower(strings.TrimSpace(expected))
	return Result{
		Algorithm: algo,
		Expected:  normalizedExpected,
		Actual:    actual,
		Match:     actual == normalizedExpected,
	}, nil
}
