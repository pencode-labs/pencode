package vscodetheme

import "github.com/onix-engine/onix/syntax"

// LookupColor resolves VS Code color IDs in stylesheets and icon contributions.
func LookupColor(colors *syntax.ThemeColors, name string) (syntax.Color, bool) {
	if field := colorField(colors, name); field != nil {
		if *field != nil {
			return **field, true
		}
		return syntax.Color{}, false
	}
	return colors.CustomColor(name)
}

func colorField(colors *syntax.ThemeColors, name string) **syntax.Color {
	switch name {
	case "editor.background":
		return &colors.EditorBackground
	case "editor.foreground":
		return &colors.EditorForeground
	case "editorGutter.background":
		return &colors.EditorGutterBackground
	case "editorLineNumber.foreground":
		return &colors.EditorLineNumberForeground
	case "editorCursor.foreground":
		return &colors.EditorCursorForeground
	case "editor.selectionBackground":
		return &colors.EditorSelectionBackground
	case "foreground":
		return &colors.Foreground
	case "descriptionForeground":
		return &colors.DescriptionForeground
	case "icon.foreground":
		return &colors.IconForeground
	case "focusBorder":
		return &colors.FocusBorder
	case "window.activeBorder":
		return &colors.WindowActiveBorder
	case "widget.border":
		return &colors.WidgetBorder
	case "widget.shadow":
		return &colors.WidgetShadow
	case "errorForeground":
		return &colors.ErrorForeground
	case "inputValidation.errorBackground":
		return &colors.InputValidationErrorBackground
	case "button.background":
		return &colors.ButtonBackground
	case "button.foreground":
		return &colors.ButtonForeground
	case "button.border":
		return &colors.ButtonBorder
	case "button.hoverBackground":
		return &colors.ButtonHoverBackground
	case "button.secondaryBackground":
		return &colors.ButtonSecondaryBackground
	case "button.secondaryForeground":
		return &colors.ButtonSecondaryForeground
	case "button.secondaryHoverBackground":
		return &colors.ButtonSecondaryHoverBackground
	case "dropdown.background":
		return &colors.DropdownBackground
	case "dropdown.foreground":
		return &colors.DropdownForeground
	case "dropdown.border":
		return &colors.DropdownBorder
	case "input.background":
		return &colors.InputBackground
	case "input.foreground":
		return &colors.InputForeground
	case "input.border":
		return &colors.InputBorder
	case "titleBar.activeBackground":
		return &colors.TitleBarActiveBackground
	case "titleBar.activeForeground":
		return &colors.TitleBarActiveForeground
	case "sideBar.background":
		return &colors.SideBarBackground
	case "sideBar.foreground":
		return &colors.SideBarForeground
	case "sideBarSectionHeader.background":
		return &colors.SideBarSectionHeaderBackground
	case "sideBarSectionHeader.foreground":
		return &colors.SideBarSectionHeaderForeground
	case "list.activeSelectionBackground":
		return &colors.ListActiveSelectionBackground
	case "list.activeSelectionForeground":
		return &colors.ListActiveSelectionForeground
	case "list.inactiveSelectionBackground":
		return &colors.ListInactiveSelectionBackground
	case "list.hoverBackground":
		return &colors.ListHoverBackground
	case "list.hoverForeground":
		return &colors.ListHoverForeground
	case "editorGroupHeader.tabsBackground":
		return &colors.EditorGroupHeaderTabsBackground
	case "editorGroup.border":
		return &colors.EditorGroupBorder
	case "editorRuler.foreground":
		return &colors.EditorRulerForeground
	case "tab.activeBackground":
		return &colors.TabActiveBackground
	case "tab.activeForeground":
		return &colors.TabActiveForeground
	case "tab.activeBorder":
		return &colors.TabActiveBorder
	case "tab.border":
		return &colors.TabBorder
	case "tab.inactiveBackground":
		return &colors.TabInactiveBackground
	case "tab.inactiveForeground":
		return &colors.TabInactiveForeground
	case "tab.hoverBackground":
		return &colors.TabHoverBackground
	case "tab.hoverForeground":
		return &colors.TabHoverForeground
	case "statusBar.background":
		return &colors.StatusBarBackground
	case "statusBar.foreground":
		return &colors.StatusBarForeground
	case "editorWidget.background":
		return &colors.EditorWidgetBackground
	case "editorWidget.foreground":
		return &colors.EditorWidgetForeground
	case "editorWidget.border":
		return &colors.EditorWidgetBorder
	case "quickInput.background":
		return &colors.QuickInputBackground
	case "quickInput.foreground":
		return &colors.QuickInputForeground
	case "quickInputList.focusBackground":
		return &colors.QuickInputListFocusBackground
	case "quickInputList.focusForeground":
		return &colors.QuickInputListFocusForeground
	case "scrollbarSlider.background":
		return &colors.ScrollbarSliderBackground
	case "toolbar.hoverBackground":
		return &colors.ToolbarHoverBackground
	case "settings.headerForeground":
		return &colors.SettingsHeaderForeground
	case "settings.headerBorder":
		return &colors.SettingsHeaderBorder
	case "settings.dropdownBackground":
		return &colors.SettingsDropdownBackground
	case "settings.dropdownForeground":
		return &colors.SettingsDropdownForeground
	case "settings.dropdownBorder":
		return &colors.SettingsDropdownBorder
	case "textLink.foreground":
		return &colors.TextLinkForeground
	}
	return nil
}
