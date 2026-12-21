package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var httpClient = &http.Client{Timeout: 10 * time.Minute}

func configureHTTPClient(proxyRawURL string) error {
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DisableCompression:  true,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}

	if proxyRawURL != "" {
		parsedProxyURL, err := url.Parse(proxyRawURL)
		if err != nil {
			return fmt.Errorf("invalid proxy URL %q: %w", proxyRawURL, err)
		}
		if parsedProxyURL.Scheme == "" {
			return fmt.Errorf("proxy URL must include scheme")
		}
		switch parsedProxyURL.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return fmt.Errorf("unsupported proxy scheme %q", parsedProxyURL.Scheme)
		}
		if parsedProxyURL.Host == "" {
			return fmt.Errorf("proxy URL must include host and port")
		}
		transport.Proxy = http.ProxyURL(parsedProxyURL)
		fmt.Printf("Proxy enabled: %s\n", parsedProxyURL.String())
	} else {
		fmt.Println("Proxy disabled. Using environment proxy if configured.")
	}

	httpClient = &http.Client{Transport: transport, Timeout: 10 * time.Minute}
	return nil
}

func getImageList(rawURL string) (ImageList, error) {
	var imageList ImageList

	resp, err := httpClient.Get(rawURL)
	if err != nil {
		return imageList, fmt.Errorf("error fetching XML: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return imageList, fmt.Errorf("XML request failed with status code %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return imageList, fmt.Errorf("error reading response body: %w", err)
	}
	if err := xml.Unmarshal(body, &imageList); err != nil {
		return imageList, fmt.Errorf("error parsing XML: %w", err)
	}
	return imageList, nil
}

func imageFileNameFromURL(rawURL string) (string, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	fileName := path.Base(parsedURL.Path)
	if fileName == "." || fileName == "/" || fileName == "" {
		return "download.bin", nil
	}
	return fileName, nil
}

func parseContentRangeTotal(contentRange string) int64 {
	contentRange = strings.TrimSpace(contentRange)
	if contentRange == "" {
		return -1
	}
	index := strings.LastIndex(contentRange, "/")
	if index < 0 || index+1 >= len(contentRange) {
		return -1
	}
	totalText := strings.TrimSpace(contentRange[index+1:])
	if totalText == "*" {
		return -1
	}
	total, err := strconv.ParseInt(totalText, 10, 64)
	if err != nil {
		return -1
	}
	return total
}

func validateImageTail(filePath, rawURL string) error {
	lowerURL := strings.ToLower(rawURL)

	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return err
	}
	size := stat.Size()
	if size <= 0 {
		return fmt.Errorf("empty file")
	}

	if strings.HasSuffix(lowerURL, ".jpg") || strings.HasSuffix(lowerURL, ".jpeg") {
		if size < 2 {
			return fmt.Errorf("jpeg file too small")
		}
		if _, err := file.Seek(-2, io.SeekEnd); err != nil {
			return err
		}
		tail := make([]byte, 2)
		if _, err := io.ReadFull(file, tail); err != nil {
			return err
		}
		if tail[0] != 0xFF || tail[1] != 0xD9 {
			return fmt.Errorf("jpeg missing EOI marker FF D9")
		}
		return nil
	}

	if strings.HasSuffix(lowerURL, ".png") {
		pngTail := []byte{0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82}
		if size < int64(len(pngTail)) {
			return fmt.Errorf("png file too small")
		}
		if _, err := file.Seek(-int64(len(pngTail)), io.SeekEnd); err != nil {
			return err
		}
		tail := make([]byte, len(pngTail))
		if _, err := io.ReadFull(file, tail); err != nil {
			return err
		}
		if !bytes.Equal(tail, pngTail) {
			return fmt.Errorf("png missing IEND marker")
		}
	}
	return nil
}

func downloadImage(rawURL, dir string, retryOpt ...int) error {
	maxRetries := 9999999999999
	if len(retryOpt) > 0 {
		maxRetries = retryOpt[0]
	}
	if maxRetries <= 0 {
		maxRetries = 9999999999999
	}

	if err := os.MkdirAll(dir, os.ModePerm); err != nil {
		return err
	}

	fileName, err := imageFileNameFromURL(rawURL)
	if err != nil {
		return err
	}
	filePath := filepath.Join(dir, fileName)
	partPath := filePath + ".part"

	if _, err := os.Stat(filePath); err == nil {
		if _, partErr := os.Stat(partPath); partErr == nil {
			_ = os.Remove(partPath)
			fmt.Printf("Final file already exists, removed stale part file: %s\n", partPath)
		}
		return nil
	}

	var lastErr error
	remoteETag := ""
	remoteLastModified := ""

	for attempt := 1; attempt <= maxRetries; attempt++ {
		var offset int64
		if stat, err := os.Stat(partPath); err == nil {
			offset = stat.Size()
		}

		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		req.Header.Set("Accept-Encoding", "identity")

		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
			if remoteETag != "" {
				req.Header.Set("If-Range", remoteETag)
			} else if remoteLastModified != "" {
				req.Header.Set("If-Range", remoteLastModified)
			}
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
			continue
		}

		appendMode := false
		expectedTotal := int64(-1)
		remoteETag = resp.Header.Get("ETag")
		remoteLastModified = resp.Header.Get("Last-Modified")

		switch {
		case offset > 0 && resp.StatusCode == http.StatusPartialContent:
			appendMode = true
			if total := parseContentRangeTotal(resp.Header.Get("Content-Range")); total >= 0 {
				expectedTotal = total
			} else if resp.ContentLength >= 0 {
				expectedTotal = offset + resp.ContentLength
			}

		case offset > 0 && resp.StatusCode == http.StatusOK:
			_ = os.Remove(partPath)
			offset = 0
			if resp.ContentLength >= 0 {
				expectedTotal = resp.ContentLength
			}

		case offset == 0 && resp.StatusCode == http.StatusOK:
			if resp.ContentLength >= 0 {
				expectedTotal = resp.ContentLength
			}

		case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
			total := parseContentRangeTotal(resp.Header.Get("Content-Range"))
			_ = resp.Body.Close()
			if total >= 0 && offset == total {
				if err := validateImageTail(partPath, rawURL); err != nil {
					_ = os.Remove(partPath)
					lastErr = fmt.Errorf("completed partial file failed validation: %w", err)
					time.Sleep(time.Duration(attempt) * 2 * time.Second)
					continue
				}
				_ = os.Remove(filePath)
				if err := os.Rename(partPath, filePath); err != nil {
					return err
				}
				fmt.Printf("Downloaded %s\n", filePath)
				return nil
			}
			_ = os.Remove(partPath)
			lastErr = fmt.Errorf("range not satisfiable, restart download")
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
			continue

		default:
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("HTTP request failed with status code %d", resp.StatusCode)
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
			continue
		}

		flags := os.O_CREATE | os.O_WRONLY
		if appendMode {
			flags |= os.O_APPEND
		} else {
			flags |= os.O_TRUNC
		}

		file, err := os.OpenFile(partPath, flags, 0644)
		if err != nil {
			_ = resp.Body.Close()
			return err
		}

		written, copyErr := io.Copy(file, resp.Body)
		closeErr := file.Close()
		bodyCloseErr := resp.Body.Close()

		if copyErr != nil {
			lastErr = fmt.Errorf("download interrupted on attempt %d, wrote %d bytes this time: %w", attempt, written, copyErr)
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
			continue
		}
		if closeErr != nil {
			lastErr = closeErr
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
			continue
		}
		if bodyCloseErr != nil {
			lastErr = bodyCloseErr
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
			continue
		}

		stat, err := os.Stat(partPath)
		if err != nil {
			return err
		}
		currentSize := stat.Size()

		if expectedTotal >= 0 {
			if currentSize == expectedTotal {
				if err := validateImageTail(partPath, rawURL); err != nil {
					lastErr = fmt.Errorf("file size matched but image tail invalid: %w", err)
					time.Sleep(time.Duration(attempt) * 2 * time.Second)
					continue
				}
				_ = os.Remove(filePath)
				if err := os.Rename(partPath, filePath); err != nil {
					return err
				}
				fmt.Printf("Downloaded %s, size=%d\n", filePath, currentSize)
				return nil
			}
			if currentSize > expectedTotal {
				_ = os.Remove(partPath)
				lastErr = fmt.Errorf("downloaded size is larger than expected: got %d, expected %d", currentSize, expectedTotal)
				time.Sleep(time.Duration(attempt) * 2 * time.Second)
				continue
			}
			lastErr = fmt.Errorf("partial download: got %d/%d bytes", currentSize, expectedTotal)
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
			continue
		}

		if err := validateImageTail(partPath, rawURL); err != nil {
			lastErr = fmt.Errorf("image tail invalid without content-length: %w", err)
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
			continue
		}

		_ = os.Remove(filePath)
		if err := os.Rename(partPath, filePath); err != nil {
			return err
		}
		fmt.Printf("Downloaded %s, size=%d\n", filePath, currentSize)
		return nil
	}

	return fmt.Errorf("download failed after %d attempts, partial file kept at %s, last error: %w", maxRetries, partPath, lastErr)
}

func notify(baseURL, key, title, content string) {
	if baseURL == "" {
		fmt.Println("消息推送失败：notifyBaseUrl为空")
		return
	}
	if key == "" {
		fmt.Println("消息推送失败：notifyKey为空")
		return
	}

	fullURL := baseURL + "push?pushkey=" + key + "&text=" + url.QueryEscape(title) + "&desp=" + url.QueryEscape(content) + "&type=markdown"
	response, err := httpClient.Get(fullURL)
	if err != nil {
		fmt.Println("消息推送失败：", err)
		return
	}
	defer response.Body.Close()
}
