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
)
