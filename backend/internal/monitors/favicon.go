package monitors

import (
	"context"
	"embed"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const (
	maxFaviconSize = 512 * 1024
	maxPageSize    = 1024 * 1024
)

//go:embed default-favicon.svg
var defaultFavicon embed.FS

type faviconCandidate struct {
	url   *url.URL
	rank  int
	order int
}

func fetchFavicon(ctx context.Context, siteURL string) ([]byte, string) {
	parsed, err := url.Parse(siteURL)
	if err != nil || parsed.Hostname() == "" {
		return fallbackFavicon()
	}

	requestCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	client := faviconHTTPClient()

	homepageURL := *parsed
	homepageURL.Path = "/"
	homepageURL.RawPath = ""
	homepageURL.RawQuery = ""
	homepageURL.Fragment = ""
	homepageURL.User = nil
	homepage, err := getFaviconResponse(requestCtx, client, &homepageURL)
	candidates := make([]faviconCandidate, 0)
	if err == nil {
		pageURL := homepage.Request.URL
		if isHTML(homepage.Header.Get("Content-Type")) {
			body, readErr := io.ReadAll(io.LimitReader(homepage.Body, maxPageSize+1))
			if readErr == nil && len(body) <= maxPageSize {
				candidates = discoverFavicons(body, pageURL)
			}
		}
		homepage.Body.Close()
		candidates = append(candidates, faviconCandidate{url: faviconURL(pageURL), rank: 10})
	}
	candidates = append(candidates, faviconCandidate{url: faviconURL(&homepageURL), rank: 10})

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].rank == candidates[j].rank {
			return candidates[i].order < candidates[j].order
		}
		return candidates[i].rank < candidates[j].rank
	})
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		if candidate.url == nil {
			continue
		}
		candidateURL := candidate.url.String()
		if _, exists := seen[candidateURL]; exists {
			continue
		}
		seen[candidateURL] = struct{}{}

		data, contentType, err := fetchImage(requestCtx, client, candidate.url)
		if err == nil {
			return data, contentType
		}
	}
	return fallbackFavicon()
}

func faviconHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{DialContext: dialPublicHost},
		Timeout:   7 * time.Second,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 5 || (request.URL.Scheme != "http" && request.URL.Scheme != "https") {
				return http.ErrUseLastResponse
			}
			request.URL.User = nil
			return nil
		},
	}
}

func getFaviconResponse(ctx context.Context, client *http.Client, target *url.URL) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "UptimeApp favicon fetcher")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, errors.New("favicon request did not return 200 OK")
	}
	return response, nil
}

func discoverFavicons(page []byte, pageURL *url.URL) []faviconCandidate {
	document, err := html.Parse(strings.NewReader(string(page)))
	if err != nil {
		return nil
	}

	candidates := make([]faviconCandidate, 0)
	nodes := []*html.Node{document}
	order := 0
	for len(nodes) > 0 {
		last := len(nodes) - 1
		node := nodes[last]
		nodes = nodes[:last]
		if node.Type == html.ElementNode && node.Data == "link" {
			href, rel := "", ""
			for _, attribute := range node.Attr {
				switch strings.ToLower(attribute.Key) {
				case "href":
					href = strings.TrimSpace(attribute.Val)
				case "rel":
					rel = strings.ToLower(attribute.Val)
				}
			}
			if rank, ok := faviconRank(rel); ok && href != "" {
				if reference, err := url.Parse(href); err == nil {
					candidateURL := pageURL.ResolveReference(reference)
					if (candidateURL.Scheme == "http" || candidateURL.Scheme == "https") && candidateURL.Hostname() != "" {
						candidateURL.User = nil
						candidates = append(candidates, faviconCandidate{url: candidateURL, rank: rank, order: order})
						order++
					}
				}
			}
		}
		for child := node.LastChild; child != nil; child = child.PrevSibling {
			nodes = append(nodes, child)
		}
	}
	return candidates
}

func faviconRank(rel string) (int, bool) {
	for _, value := range strings.Fields(rel) {
		switch value {
		case "icon":
			return 0, true
		case "apple-touch-icon", "apple-touch-icon-precomposed":
			return 1, true
		case "mask-icon":
			return 2, true
		}
	}
	return 0, false
}

func faviconURL(siteURL *url.URL) *url.URL {
	if siteURL == nil {
		return nil
	}
	faviconURL := *siteURL
	faviconURL.Path = "/favicon.ico"
	faviconURL.RawPath = ""
	faviconURL.RawQuery = ""
	faviconURL.Fragment = ""
	faviconURL.User = nil
	return &faviconURL
}

func isHTML(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mediaType == "text/html" || mediaType == "application/xhtml+xml")
}

func fetchImage(ctx context.Context, client *http.Client, target *url.URL) ([]byte, string, error) {
	response, err := getFaviconResponse(ctx, client, target)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()

	data, err := io.ReadAll(io.LimitReader(response.Body, maxFaviconSize+1))
	if err != nil || len(data) == 0 || len(data) > maxFaviconSize {
		return nil, "", errors.New("favicon response has an invalid size")
	}
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if !strings.HasPrefix(contentType, "image/") {
		if len(data) >= 4 && data[0] == 0 && data[1] == 0 && data[2] == 1 && data[3] == 0 {
			contentType = "image/x-icon"
		} else {
			return nil, "", errors.New("favicon response is not an image")
		}
	}
	return data, contentType, nil
}

func dialPublicHost(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		return nil, errors.New("favicon host has no IP addresses")
	}

	dialer := &net.Dialer{Timeout: 3 * time.Second}
	var lastErr error
	for _, address := range addresses {
		if !isPublicIP(address.IP) {
			return nil, errors.New("favicon host resolved to a non-public address")
		}
		connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.IP.String(), port))
		if err == nil {
			return connection, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func isPublicIP(ip net.IP) bool {
	ip = ip.To4()
	if ip == nil {
		ip = ip.To16()
	}
	if ip == nil || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1]&0xc0 == 64 {
		return false
	}
	return true
}

func fallbackFavicon() ([]byte, string) {
	data, err := defaultFavicon.ReadFile("default-favicon.svg")
	if err != nil {
		return []byte{}, "image/svg+xml"
	}
	return data, "image/svg+xml"
}
