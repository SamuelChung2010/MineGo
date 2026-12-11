package gui

import s "github.com/egoist/mygo/style"

// Shared style bundles, built once so mounting elements allocates nothing and
// theme tokens (s.Palette) automatically follow light/dark appearance.
var (
	rootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Stretch),
		s.Background(s.Palette.Background),
	)

	sidebarWrapStyle = s.Of(
		s.Width(220),
		s.Height(s.Fill),
		s.NoShrink(true),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(s.Palette.Border),
	)

	brandBoxStyle = s.Of(
		s.Padding(20, 16, 12, 16),
		s.Gap(2),
	)

	brandTitleStyle = s.Of(
		s.FontSize(20),
		s.FontWeight(s.Bold),
		s.TextColor(s.Palette.Accent),
	)

	sidebarListStyle = s.Of(
		s.Grow(1),
		s.Width(s.Fill),
	)

	sidebarFooterStyle = s.Of(
		s.Padding(12, 16),
		s.Gap(4),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
	)

	contentScrollStyle = s.Of(
		s.Grow(1),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	)

	pageContainerStyle = s.Of(
		s.Width(s.Fill),
		s.MaxWidth(860),
		s.Padding(24),
		s.Gap(16),
	)

	pageHeaderRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(12),
	)

	cardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(18),
		s.Gap(12),
		s.Radius(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.06)}),
	)

	heroCardStyle = s.Of(
		cardStyle,
		s.Padding(20),
		s.Gap(16),
		s.BorderColor(s.Palette.Accent),
	)

	listItemRowStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(8),
		s.Gap(10),
		s.Align(s.Center),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)

	pageTitleStyle = s.Of(
		s.FontSize(22),
		s.FontWeight(s.Bold),
	)

	cardTitleStyle = s.Of(
		s.FontSize(15),
		s.FontWeight(s.Semibold),
	)

	mutedStyle = s.TextColor(s.Palette.TextMuted)

	captionStyle = s.Of(
		s.FontSize(12),
		s.TextColor(s.Palette.TextMuted),
	)

	strongStyle = s.FontWeight(s.Semibold)

	primaryLaunchBtnStyle = s.Of(
		s.Padding(10, 28),
		s.FontSize(15),
		s.FontWeight(s.Semibold),
		s.Radius(8),
	)

	progressBarStyle = s.Of(
		s.Height(8),
		s.Radius(4),
	)

	badgeSuccessStyle = s.Of(
		s.Background(s.Palette.Success),
		s.TextColor(s.Palette.AccentText),
	)

	badgeAccentStyle = s.Of(
		s.Background(s.Palette.Accent),
		s.TextColor(s.Palette.AccentText),
	)

	badgeDangerStyle = s.Of(
		s.Background(s.Palette.Danger),
		s.TextColor(s.Palette.AccentText),
	)

	badgeWarningStyle = s.Of(
		s.Background(s.Palette.Warning),
		s.TextColor(s.Palette.InverseText),
	)

	badgeMutedStyle = s.Of(
		s.Background(s.Palette.Border),
		s.TextColor(s.Palette.TextMuted),
	)

	errorBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 14),
		s.Radius(8),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Danger),
	)

	successBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 14),
		s.Radius(8),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Success),
	)

	errorTextStyle   = s.TextColor(s.Palette.Danger)
	successTextStyle = s.TextColor(s.Palette.Success)

	selectTriggerStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(34),
		s.Padding(6, 12),
		s.Radius(6),
		s.Justify(s.SpaceBetween),
		s.Align(s.Center),
		s.Gap(8),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.FocusVisible(s.BorderColor(s.Palette.Focus)),
	)

	selectPopupStyle = s.Of(
		s.MinWidth(240),
		s.Padding(4),
		s.Gap(2),
		s.Radius(8),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(0, 0, 0, 0.16)}),
	)

	selectItemStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(6, 10),
		s.Radius(6),
		s.Gap(8),
		s.Align(s.Center),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Focused(s.Background(s.Palette.SurfaceHover)),
		s.Checked(s.Background(s.Palette.Selection)),
	)

	taskManagerBodyStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Start),
		s.Gap(16),
	)

	taskSummaryColStyle = s.Of(
		s.Basis(200),
		s.MinWidth(140),
		s.MaxWidth(210),
		s.Shrink(1),
		s.Padding(18),
		s.Gap(16),
		s.Radius(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.06)}),
	)

	taskMetricBlockStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(6),
	)

	taskMetricTitleStyle = s.Of(
		s.FontSize(13),
		s.FontWeight(s.Semibold),
		s.TextColor(s.Palette.TextMuted),
	)

	taskMetricValueStyle = s.Of(
		s.FontSize(24),
		s.FontWeight(s.Bold),
		s.TextColor(s.Palette.Text),
		s.SingleLine(true),
	)

	taskCardsColStyle = s.Of(
		s.Grow(1),
		s.Basis(340),
		s.MinWidth(280),
		s.Shrink(1),
		s.Gap(12),
	)

	taskStepListStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(6),
	)

	taskStepRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(8),
	)

	taskStepStatusBaseStyle = s.Of(
		s.Width(48),
		s.NoShrink(true),
		s.FontSize(12),
		s.FontWeight(s.Semibold),
		s.SingleLine(true),
	)

	taskStepDoneStyle = s.Of(
		taskStepStatusBaseStyle,
		s.TextColor(s.Palette.Success),
	)

	taskStepActiveStyle = s.Of(
		taskStepStatusBaseStyle,
		s.TextColor(s.Palette.Accent),
	)

	taskStepQueuedStyle = s.Of(
		taskStepStatusBaseStyle,
		s.TextColor(s.Palette.TextMuted),
	)

	taskStepFailedStyle = s.Of(
		taskStepStatusBaseStyle,
		s.TextColor(s.Palette.Danger),
	)

	taskStepLabelStyle = s.Of(
		s.FontSize(13),
		s.TextColor(s.Palette.Text),
	)

	taskStepLabelActiveStyle = s.Of(
		taskStepLabelStyle,
		strongStyle,
	)

	taskStepLabelMutedStyle = s.Of(
		s.FontSize(13),
		s.TextColor(s.Palette.TextMuted),
	)

	// Task #52: download navigation, install page, account section.
	contentHostStyle = s.Of(
		s.Grow(1),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	)

	downloadHubRowStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Stretch),
	)

	downloadSubSidebarStyle = s.Of(
		s.Width(164),
		s.Height(s.Fill),
		s.NoShrink(true),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(s.Palette.Border),
	)

	installHeaderCardStyle = s.Of(
		cardStyle,
		s.Padding(14, 16),
	)

	installBackBtnStyle = s.Of(
		s.Padding(6, 10),
		s.Radius(6),
		s.NoShrink(true),
	)

	installBlockIconStyle = s.Of(
		s.Width(32),
		s.Height(32),
		s.NoShrink(true),
	)

	loaderCardStyle = s.Of(
		s.Width(s.Fill),
		s.Radius(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.06)}),
		s.Overflow(s.Clip),
	)

	loaderCardHeaderRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Padding(4, 10, 4, 4),
		s.Gap(8),
	)

	loaderCardTriggerStyle = s.Of(
		s.Grow(1),
		s.Align(s.Center),
		s.Padding(10, 12),
		s.Radius(8),
		s.Gap(12),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)

	loaderCardNameStyle = s.Of(
		s.Width(96),
		s.NoShrink(true),
		s.FontSize(15),
		s.FontWeight(s.Semibold),
	)

	loaderCardPanelStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 14, 14, 14),
		s.Gap(8),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
	)

	loaderVersionScrollStyle = s.Of(
		s.Width(s.Fill),
		s.MaxHeight(260),
	)

	loaderVersionRowStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(8, 12),
		s.Radius(8),
		s.Gap(10),
		s.Align(s.Center),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)

	loaderVersionRowSelectedStyle = s.Of(
		loaderVersionRowStyle,
		s.BorderColor(s.Palette.Accent),
		s.Background(s.Palette.Selection),
	)

	installActionRowStyle = s.Of(
		s.Width(s.Fill),
		s.Justify(s.Center),
		s.Padding(8, 0, 0, 0),
	)

	installAttributionStyle = s.Of(
		s.Width(s.Fill),
		s.Justify(s.Center),
	)

	accountRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(12),
	)

	avatarFrameStyle = s.Of(
		s.Width(42),
		s.Height(42),
		s.NoShrink(true),
		s.Radius(8),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)

	microsoftPlaceholderCardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Radius(8),
		s.Gap(8),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)

	// Task #53: community content search, list, and detail page styles (Palette-only).
	contentFieldStyle = s.Of(
		s.Gap(4),
		s.MinWidth(140),
	)

	contentFieldLabelStyle = s.Of(
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.TextColor(s.Palette.TextMuted),
	)

	contentVersionRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(4),
	)

	contentVersionDropBtnStyle = s.Of(
		s.MinHeight(34),
		s.Padding(6, 10),
		s.Radius(6),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.FocusVisible(s.BorderColor(s.Palette.Focus)),
	)

	contentSelectPopupScrollStyle = s.Of(
		s.Width(s.Fill),
		s.MaxHeight(280),
	)

	contentCategoryChildItemStyle = s.Of(
		selectItemStyle,
		s.Padding(6, 10, 6, 22),
	)

	warningBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 14),
		s.Radius(8),
		s.Align(s.Center),
		s.Gap(8),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Warning),
	)

	warningTextStyle = s.TextColor(s.Palette.Warning)

	contentRowCardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Radius(10),
		s.Gap(12),
		s.Align(s.Start),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.FocusVisible(s.BorderColor(s.Palette.Focus)),
	)

	contentIconFrameStyle = s.Of(
		s.Width(48),
		s.Height(48),
		s.NoShrink(true),
		s.Radius(8),
		s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)

	contentDetailIconFrameStyle = s.Of(
		contentIconFrameStyle,
		s.Width(56),
		s.Height(56),
		s.Radius(10),
	)

	contentTagBadgeStyle = s.Of(
		s.Background(s.Palette.Background),
		s.TextColor(s.Palette.TextMuted),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)

	contentLoaderBadgeStyle = s.Of(
		s.Background(s.Palette.Selection),
		s.TextColor(s.Palette.Text),
	)

	contentMetaRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(6),
		s.Wrap(true),
	)

	contentStateCardStyle = s.Of(
		cardStyle,
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(28, 20),
		s.Gap(10),
	)

	contentLoadMoreRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(8, 0),
		s.Gap(10),
	)

	contentDetailHeaderStyle = s.Of(
		cardStyle,
		s.Padding(16, 18),
		s.Gap(12),
	)

	contentFileGroupCardStyle = s.Of(
		s.Width(s.Fill),
		s.Radius(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.06)}),
		s.Overflow(s.Clip),
	)

	contentFileRowStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(8),
		s.Gap(10),
		s.Align(s.Center),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
)
