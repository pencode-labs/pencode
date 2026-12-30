package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/internal/localstate"
	"github.com/pencode-labs/pencode/output"
)

const (
	pencodeMarketRefreshInterval = 6 * time.Hour
	pencodeMarketRetryInterval   = 15 * time.Minute
)

type pencodeMarketCatalog struct {
	logos     marketLogos
	CheckedAt time.Time            `json:"checkedAt"`
	Listings  []extensions.Listing `json:"listings"`
}

type pencodeMarketCatalogTask struct {
	cancel   context.CancelFunc
	done     chan struct{}
	owner    *pencodeProject
	err      error
	cacheErr error
	catalog  pencodeMarketCatalog
}

func marketCatalogPath(directory string, source extensions.Marketplace, platform [2]string) string {
	if directory == "" {
		return ""
	}
	key := sha256.Sum256([]byte(source.Source + "\x00" + source.GitHub + "\x00" + platform[0] + "\x00" + platform[1]))
	return filepath.Join(directory, fmt.Sprintf("marketplace-v2-%x.json", key))
}

func readMarketCatalog(file string) pencodeMarketCatalog {
	if file != "" {
		if data, err := localstate.Read(file); err == nil {
			var catalog pencodeMarketCatalog
			if json.Unmarshal(data, &catalog) == nil && !catalog.CheckedAt.IsZero() {
				catalog.loadLogos()
				return catalog
			}
		}
	}
	return pencodeMarketCatalog{}
}

func (model *workspaceModel) pollMarketCatalog() bool {
	m := model.market
	if task := m.catalogTask; task != nil {
		select {
		case <-task.done:
			task.cancel()
			m.catalogTask = nil
			model.applyMarketCatalog(task)
			return true
		default:
			return false
		}
	}
	if m.platform[0] == "" || m.pending[""] != nil {
		return false
	}
	if time.Now().Before(m.catalogDue) {
		// Other updates can consume an earlier wake before this deadline.
		if model.app != nil && model.app.WakeAt != nil {
			model.app.WakeAt(m.catalogDue)
		}
		return false
	}
	model.startMarketCatalog()
	return true
}

func (model *workspaceModel) startMarketCatalog() {
	m := model.market
	wake := model.backgroundWake()
	ctx, cancel := context.WithCancel(output.WithStore(context.Background(), model.outputStore()))
	task := &pencodeMarketCatalogTask{cancel: cancel, done: make(chan struct{}), owner: m.project}
	m.catalogTask = task
	source, platform, directory := m.source, m.platform, m.cacheDirectory
	go func() {
		if wake != nil {
			defer wake()
		}
		defer close(task.done)
		task.catalog.Listings, task.err = source.List(ctx, platform[0], platform[1])
		if task.err != nil {
			return
		}
		task.catalog.loadLogos()
		task.catalog.CheckedAt = time.Now()
		if file := marketCatalogPath(directory, source, platform); file != "" && ctx.Err() == nil {
			data, err := json.Marshal(task.catalog)
			if err == nil {
				err = localstate.Write(file, data)
			}
			task.cacheErr = err
		}
	}()
}

func (model *workspaceModel) applyMarketCatalog(task *pencodeMarketCatalogTask) {
	m := model.market
	m.catalogError = task.err
	if task.err != nil {
		m.catalogDue = time.Now().Add(pencodeMarketRetryInterval)
		model.logProjectOutput(task.owner, extensions.MarketplaceOutputChannelName, "[ERROR] "+task.err.Error())
	} else {
		m.listings, m.catalogLogos = task.catalog.Listings, task.catalog.logos
		m.catalogDue = task.catalog.CheckedAt.Add(pencodeMarketRefreshInterval)
		m.revision++
		model.logProjectOutput(task.owner, extensions.MarketplaceOutputChannelName, "[INFO] Available extensions: "+strconv.Itoa(len(m.listings)))
		for _, listing := range m.listings {
			if listing.Problem != "" {
				model.logProjectOutput(task.owner, extensions.MarketplaceOutputChannelName, "[ERROR] "+listing.Name+": "+listing.Problem)
			}
		}
		if task.cacheErr != nil {
			model.logProjectOutput(task.owner, extensions.MarketplaceOutputChannelName, "[ERROR] Marketplace cache: "+task.cacheErr.Error())
		}
	}
	// Arm the next update even if completion leaves the window idle.
	if model.app != nil && model.app.WakeAt != nil {
		model.app.WakeAt(m.catalogDue)
	}
}
