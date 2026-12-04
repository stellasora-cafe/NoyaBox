package toolbox

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/stellasora-cafe/ss-cafe-tool/jploc"
)

type cloudNetwork struct {
	selector     *jploc.BestCFSelector
	enabled      atomic.Bool
	settingsPath string
}

type trackerNetworkSettings struct {
	BestCF bool `json:"best_cf"`
}

func newCloudNetwork(dataDir string) *cloudNetwork {
	n := &cloudNetwork{selector: jploc.NewBestCFSelector(dataDir), settingsPath: filepath.Join(dataDir, "tracker-network.json")}
	settings := trackerNetworkSettings{BestCF: true}
	if data, err := os.ReadFile(n.settingsPath); err == nil {
		_ = json.Unmarshal(data, &settings)
	}
	n.enabled.Store(settings.BestCF)
	return n
}

func (n *cloudNetwork) setEnabled(enabled bool) error {
	data, err := json.Marshal(trackerNetworkSettings{BestCF: enabled})
	if err != nil {
		return err
	}
	if err := steamAtomicWrite(n.settingsPath, data); err != nil {
		return err
	}
	n.enabled.Store(enabled)
	return nil
}

func (n *cloudNetwork) transportFor(rawURL string) http.RoundTripper {
	if n.enabled.Load() {
		if host := jploc.BestCFHost(rawURL); host != "" {
			client := jploc.NewPreferredHTTPClient(nil, host, n.selector)
			if client.Transport != nil {
				return client.Transport
			}
		}
	}
	return http.DefaultTransport
}

func (n *cloudNetwork) RoundTrip(req *http.Request) (*http.Response, error) {
	return n.transportFor(req.URL.String()).RoundTrip(req)
}
