package workbench

import (
	"context"
	"errors"
	"os"
	"runtime"

	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/internal/localstate"
)

func (c *pencodeConnection) loadProfiles() {
	var err error
	if runtime.GOOS == "js" {
		_, err = localstate.Read(connection.ProfilePath())
		c.vaultExists = err == nil
	} else {
		c.profiles, err = connection.ReadProfiles(connection.ProfilePath())
		if c.profiles == nil {
			c.profileLoadError = err
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		c.setMessage(err.Error(), true)
	}
}

func (c *pencodeConnection) saveProfiles(profiles []connection.Profile) error {
	name := connection.ProfilePath()
	if runtime.GOOS == "js" {
		if err := c.vault.Save(name, profiles); err != nil {
			return err
		}
		c.vaultExists = true
		return nil
	}
	if c.profileLoadError != nil {
		return c.profileLoadError
	}
	return connection.SaveProfiles(name, profiles)
}

func (model *workspaceModel) requestBrowserUnlock() bool {
	c := model.session.connection
	if runtime.GOOS != "js" || c.vault != nil || !c.vaultExists {
		return false
	}
	model.promptBrowserVault()
	return true
}

func (model *workspaceModel) promptBrowserVault() {
	c := model.session.connection
	c.open, c.vaultPrompt, c.passwordFocus = true, true, true
	c.password = ""
	c.passwordRequest = &pencodeAuthenticationRequest{ctx: context.Background()}
	c.setMessage("", false)
}

func (model *workspaceModel) unlockBrowserVault() {
	c := model.session.connection
	data, err := localstate.Read(connection.ProfilePath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		c.setMessage(model.tr("读取连接配置失败：")+err.Error(), true)
		return
	}
	c.vaultExists = err == nil
	vault, profiles, err := connection.UnlockProfiles(data, c.password)
	if err != nil {
		c.setMessage(model.tr(err.Error()), true)
		c.password, c.passwordFocus = "", true
		model.clearPasswordControl()
		return
	}
	c.vault, c.profiles = vault, profiles
	recent := c.vaultRecent
	model.clearConnectionPassword()
	c.setMessage("", false)
	if c.formOpen {
		model.saveConnectionForm()
	} else if recent != nil {
		model.openRecentProject(*recent)
	}
}
