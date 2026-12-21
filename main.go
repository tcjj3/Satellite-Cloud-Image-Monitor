package main

import (
	"flag"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	xmlURL      = flag.String("xmlURL", "http://img.nsmc.org.cn/CLOUDIMAGE/FY4B/AGRI/GCLR/SEC/xml/FY4B-china-72h.xml", "XML URL")
	checkCount  = flag.Int("checkCount", 5, "XML image check count")
	dateFormat  = flag.String("dateFormat", "2006/20060102/", "Date directory path format")
	outputDir   = flag.String("outputDir", "./archived", "Output directory path")
	filterReg   = flag.String("filterReg", ".*thumb.*", "Image name filter regular expression")
	updateInterval = flag.Duration("updateInterval", 15*time.Minute, "Monitor polling interval")

	proxyURL        = flag.String("proxyURL", "", "Proxy URL, example: http://127.0.0.1:7890, socks5://127.0.0.1:7890")
	downloadRetries = flag.Int("downloadRetries", 9999999999999, "Max retry count for each image download")

	notifyBaseUrl = flag.String("notifyBaseUrl", "", "Pushdeer Notify Base URL")
	notifyKey     = flag.String("notifyKey", "", "Pushdeer Notify Key")
	notifyPrefix  = flag.String("notifyPrefix", "[CloudMonitor]", "Pushdeer notify title prefix")
)

var downloadingURLs = struct {
	sync.Mutex
	items map[string]struct{}
}{
	items: make(map[string]struct{}),
}

func tryMarkDownloading(rawURL string) bool {
	downloadingURLs.Lock()
	defer downloadingURLs.Unlock()

	if _, exists := downloadingURLs.items[rawURL]; exists {
		return false
	}
	downloadingURLs.items[rawURL] = struct{}{}
	return true
}

func unmarkDownloading(rawURL string) {
	downloadingURLs.Lock()
	defer downloadingURLs.Unlock()
	delete(downloadingURLs.items, rawURL)
}

func normalizeURL(rawURL string) string {
	if strings.HasPrefix(rawURL, "//") {
		return "https:" + rawURL
	}
	if strings.HasPrefix(rawURL, "http://") {
		return "https://" + rawURL[len("http://"):]
	}
	return rawURL
}

func main() {
	fmt.Println("Parsing flags...")
	flag.Parse()

	if err := configureHTTPClient(*proxyURL); err != nil {
		fmt.Println("Error configuring HTTP client:", err)
		os.Exit(1)
	}

	regex, err := regexp.Compile(*filterReg)
	regEnable := true
	if err != nil {
		regEnable = false
		fmt.Println("Error compiling filter regular expression, regex filter disabled. Error: ", err)
		notify(*notifyBaseUrl, *notifyKey, *notifyPrefix+" Error compiling filter regular expression", err.Error())
	}

	if *notifyBaseUrl != "" && *notifyKey != "" {
		fmt.Println("Pushdeer notify configuration is enabled. Test notification sent.")
		notify(*notifyBaseUrl, *notifyKey, *notifyPrefix+" Startup successful.", "SCIM container is running.")
	} else {
		fmt.Println("Pushdeer notify configuration is disabled.")
	}

	fmt.Println("Running...")

	for {
		imgList, err := getImageList(*xmlURL)
		if err != nil {
			fmt.Println("Error getting or parsing XML, will retry after 10s. Error: ", err)
			notify(*notifyBaseUrl, *notifyKey, *notifyPrefix+" Error parsing XML", err.Error())
			time.Sleep(10 * time.Second)
			continue
		}

		downloadInfos := make([]DownloadInfo, 0)
		checkedCount := 0

		for i := 0; i < len(imgList.Images) && checkedCount < *checkCount; i++ {
			image := imgList.Images[i]

			fileName, err := imageFileNameFromURL(image.URL)
			if err != nil {
				fmt.Println("Error parsing image URL:", err)
				continue
			}
			if regEnable && regex.MatchString(fileName) {
				continue
			}

			localDir := path.Join(*outputDir, strings.Join(strings.Split(imgList.Name, " "), "-"), parseXMLTimeToTimePath(image.Time))
			localFilePath := path.Join(localDir, fileName)

			_, err = os.Stat(localFilePath)
			if os.IsNotExist(err) {
				downloadInfos = append(downloadInfos, DownloadInfo{normalizeURL(image.URL), localDir})
			} else if err != nil {
				fmt.Println("Check local image failed:", err)
			}

			checkedCount++
		}

		startedCount := 0
		fmt.Printf("Found %d new cloud image(s).\n", len(downloadInfos))

		for _, downloadInfo := range downloadInfos {
			if !tryMarkDownloading(downloadInfo.URL) {
				fmt.Printf("Skip duplicate download task: %s\n", downloadInfo.URL)
				continue
			}

			startedCount++
			go func(info DownloadInfo) {
				defer unmarkDownloading(info.URL)

				fmt.Printf("Request %s\n", info.URL)
				if err := downloadImage(info.URL, info.LocalDir, *downloadRetries); err != nil {
					fmt.Println("Error downloading image:", err)
					notify(*notifyBaseUrl, *notifyKey, *notifyPrefix+" Error downloading image", "URL: "+info.URL+"\n\nERR: "+err.Error())
				}
			}(downloadInfo)
		}

		fmt.Print("Monitor is sleeping")
		if startedCount > 0 {
			fmt.Printf(" and starting download %d new image(s)", startedCount)
		}
		fmt.Println(".")
		time.Sleep(*updateInterval)
	}
}
