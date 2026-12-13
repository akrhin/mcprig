// Package selfupdate проверяет релизы mcprig на GitHub и ставит бинарник
// релиза поверх целевого файла.
package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

// DefaultRepo — репозиторий GitHub, из релизов которого берутся сборки.
const DefaultRepo = "akrhin/mcprig"

const (
	defaultAPI     = "https://api.github.com"
	checksumsName  = "checksums.txt"
	binaryName     = "mcprig"
	maxArchiveSize = 128 << 20
	maxSumsSize    = 1 << 20
	maxBinarySize  = 256 << 20
)

// Client — доступ к релизам и установка сборки. Поля с нулевым значением
// получают умолчания в New.
type Client struct {
	Repo    string       // "" -> DefaultRepo
	API     string       // "" -> https://api.github.com
	Token   string       // "" -> без заголовка Authorization
	HTTP    *http.Client // nil -> &http.Client{Timeout: 5 * time.Minute}
	Version string       // текущая сборка: User-Agent и сравнение версий
}

// New заполняет умолчания и возвращает клиент.
func New(c Client) *Client {
	if c.Repo == "" {
		c.Repo = DefaultRepo
	}
	if c.API == "" {
		c.API = defaultAPI
	}
	c.API = strings.TrimSuffix(c.API, "/")
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 5 * time.Minute}
	}
	return &c
}

// Asset — файл релиза.
type Asset struct {
	Name string
	URL  string
}

// Release — последний релиз.
type Release struct {
	Tag     string // "v0.10.0"
	Version string // "0.10.0"
	Assets  []Asset
	Notes   string
}

// Result — что и куда установлено.
type Result struct {
	From string
	To   string
	Path string
}

// Latest запрашивает последний релиз. Черновики и пре-релизы отвергаются:
// ставить их без явного согласия нельзя.
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", c.API, c.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mcprig/"+c.userAgentVersion())
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("запрос последнего релиза: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub ответил %s на запрос последнего релиза", resp.Status)
	}
	var body struct {
		TagName    string `json:"tag_name"`
		Prerelease bool   `json:"prerelease"`
		Draft      bool   `json:"draft"`
		Body       string `json:"body"`
		Assets     []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSumsSize)).Decode(&body); err != nil {
		return nil, fmt.Errorf("разбор ответа GitHub: %w", err)
	}
	if body.Draft || body.Prerelease {
		return nil, fmt.Errorf("последний релиз %q — черновик или пре-релиз", body.TagName)
	}
	if body.TagName == "" {
		return nil, fmt.Errorf("в ответе GitHub нет tag_name")
	}
	rel := &Release{
		Tag:     body.TagName,
		Version: strings.TrimPrefix(body.TagName, "v"),
		Notes:   body.Body,
	}
	for _, a := range body.Assets {
		rel.Assets = append(rel.Assets, Asset{Name: a.Name, URL: a.URL})
	}
	return rel, nil
}

func (c *Client) userAgentVersion() string {
	if c.Version == "" {
		return "dev"
	}
	return c.Version
}

// CompareVersions сравнивает версии из числовых компонент; ведущая "v"
// допускается. Возвращает -1, 0 или 1.
func CompareVersions(a, b string) (int, error) {
	av, err := parseVersion(a)
	if err != nil {
		return 0, err
	}
	bv, err := parseVersion(b)
	if err != nil {
		return 0, err
	}
	for i := range av {
		switch {
		case av[i] < bv[i]:
			return -1, nil
		case av[i] > bv[i]:
			return 1, nil
		}
	}
	return 0, nil
}

func parseVersion(v string) ([3]int, error) {
	var out [3]int
	s := strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return out, fmt.Errorf("не версия: %q", v)
	}
	for i, p := range parts {
		if p == "" {
			return out, fmt.Errorf("не версия: %q", v)
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return out, fmt.Errorf("не версия: %q", v)
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, fmt.Errorf("не версия: %q: %w", v, err)
		}
		out[i] = n
	}
	return out, nil
}

// Apply скачивает сборку для runtime.GOOS/GOARCH, сверяет sha256 по
// checksums.txt, достаёт из архива запись mcprig и атомарно заменяет target.
// При любой ошибке проверки target остаётся прежним.
func (c *Client) Apply(ctx context.Context, rel *Release, target string) (Result, error) {
	if rel == nil {
		return Result{}, fmt.Errorf("релиз не задан")
	}
	if err := checkTarget(target); err != nil {
		return Result{}, err
	}
	archive, sums, err := c.pickAssets(rel)
	if err != nil {
		return Result{}, err
	}
	blob, err := c.download(ctx, archive.URL, maxArchiveSize)
	if err != nil {
		return Result{}, fmt.Errorf("скачивание %s: %w", archive.Name, err)
	}
	sumsBody, err := c.download(ctx, sums.URL, maxSumsSize)
	if err != nil {
		return Result{}, fmt.Errorf("скачивание %s: %w", sums.Name, err)
	}
	if err := verifyChecksum(string(sumsBody), assetBaseName(archive.URL), blob); err != nil {
		return Result{}, err
	}
	bin, err := extractBinary(blob, binaryName)
	if err != nil {
		return Result{}, err
	}
	if err := atomicfile.WriteExecutable(target, bin); err != nil {
		return Result{}, fmt.Errorf("запись %s: %w", target, err)
	}
	return Result{From: c.Version, To: rel.Version, Path: target}, nil
}

// checkTarget не даёт подменить файл, на который указывает символическая
// ссылка: замена ушла бы не туда, куда смотрит пользователь.
func checkTarget(target string) error {
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("проверка %s: %w", target, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s — символическая ссылка; укажите настоящий файл", target)
	}
	return nil
}

func (c *Client) pickAssets(rel *Release) (archive, sums Asset, err error) {
	suffix := "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	var sum *Asset
	for i := range rel.Assets {
		a := rel.Assets[i]
		if a.Name == checksumsName {
			sum = &rel.Assets[i]
			continue
		}
		if strings.HasPrefix(a.Name, binaryName+"_") && strings.HasSuffix(a.Name, suffix) {
			archive = a
		}
	}
	if sum == nil {
		err = fmt.Errorf("в релизе %s нет %s", rel.Tag, checksumsName)
		return
	}
	if archive.Name == "" {
		err = fmt.Errorf("в релизе %s нет сборки для %s/%s", rel.Tag, runtime.GOOS, runtime.GOARCH)
		return
	}
	return archive, *sum, nil
}

func (c *Client) download(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mcprig/"+c.userAgentVersion())
	if c.Token != "" && strings.HasPrefix(rawURL, c.API) {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("сервер ответил %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("файл больше %d байт", limit)
	}
	return data, nil
}

func assetBaseName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return path.Base(rawURL)
	}
	return path.Base(u.Path)
}

// verifyChecksum ищет строку checksums.txt для name и требует точного
// совпадения sha256. Строки вида "hash  name" и "hash *name" равнозначны.
func verifyChecksum(sums, name string, data []byte) error {
	want := ""
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if strings.TrimPrefix(fields[1], "*") == name {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("в %s нет контрольной суммы для %s", checksumsName, name)
	}
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != want {
		return fmt.Errorf("sha256 %s не совпадает с %s", name, checksumsName)
	}
	return nil
}

// extractBinary достаёт из tar.gz единственную запись want. Пути с выходом за
// корень архива и не-обычные файлы отвергаются.
func extractBinary(archive []byte, want string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("разбор архива: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var found []byte
	// Архив дочитывается до конца даже после находки: иначе недопустимая
	// запись после mcprig осталась бы незамеченной.
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("разбор архива: %w", err)
		}
		clean := path.Clean(hdr.Name)
		if path.IsAbs(hdr.Name) || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, fmt.Errorf("недопустимый путь в архиве: %q", hdr.Name)
		}
		if clean != want {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("%s в архиве — не обычный файл", want)
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxBinarySize+1))
		if err != nil {
			return nil, fmt.Errorf("чтение %s: %w", want, err)
		}
		if int64(len(data)) > maxBinarySize {
			return nil, fmt.Errorf("%s больше %d байт", want, maxBinarySize)
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("%s в архиве пуст", want)
		}
		if found == nil {
			found = data
		}
	}
	if found == nil {
		return nil, fmt.Errorf("в архиве нет %s", filepath.Base(want))
	}
	return found, nil
}
