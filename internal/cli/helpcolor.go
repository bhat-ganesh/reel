package cli

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/bhat-ganesh/reel/internal/ui"
)

// styleHelp colors cobra's help and usage output (`reel`, `reel help`, `reel <cmd> -h`):
// section headings, command names (aliases dimmed) and flags. The text is unchanged; the
// color functions are no-ops when stdout isn't a terminal, so `reel help | less` stays plain.
func styleHelp(root *cobra.Command) {
	cobra.AddTemplateFunc("head", func(s string) string { return ui.Bold(ui.Yellow(s)) })
	cobra.AddTemplateFunc("dim", ui.Dim)
	cobra.AddTemplateFunc("lead", leadBold)
	cobra.AddTemplateFunc("cmdcell", cmdCell)
	cobra.AddTemplateFunc("flagcolor", flagColor)

	t := root.UsageTemplate()
	for _, r := range [][2]string{
		{"Usage:{{if .Runnable}}", `{{head "Usage:"}}{{if .Runnable}}`},
		{"\n\nAliases:\n", "\n\n{{head \"Aliases:\"}}\n"},
		{"\n\nExamples:\n", "\n\n{{head \"Examples:\"}}\n"},
		{"\n\nAvailable Commands:", "\n\n{{head \"Available Commands:\"}}"},
		{"\n\nAdditional Commands:", "\n\n{{head \"Additional Commands:\"}}"},
		{"\n\nFlags:\n", "\n\n{{head \"Flags:\"}}\n"},
		{"\n\nGlobal Flags:\n", "\n\n{{head \"Global Flags:\"}}\n"},
		{"{{.Title}}", "{{head .Title}}"},
		{"{{rpad .Name .NamePadding }}", "{{cmdcell .}}"},
		{"{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}", "{{.LocalFlags.FlagUsages | trimTrailingWhitespaces | flagcolor}}"},
		{"{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}", "{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces | flagcolor}}"},
		{`Use "{{.CommandPath}} [command] --help" for more information about a command.`,
			`{{dim (printf "Use \"%s [command] --help\" for more information about a command." .CommandPath)}}`},
	} {
		t = strings.ReplaceAll(t, r[0], r[1])
	}
	root.SetUsageTemplate(t)
	root.SetHelpTemplate(strings.Replace(root.HelpTemplate(), "{{. | trimTrailingWhitespaces}}", "{{. | trimTrailingWhitespaces | lead}}", 1))
}

// cmdCell is "name, alias, alias" padded to 22 columns, the name bold cyan and aliases dim.
// Padding is computed on the plain text so the color codes don't throw the columns off.
func cmdCell(c *cobra.Command) string {
	cell := ui.Bold(ui.Cyan(c.Name()))
	plain := c.Name()
	if len(c.Aliases) > 0 {
		list := ", " + strings.Join(c.Aliases, ", ")
		cell += ui.Dim(list)
		plain += list
	}
	if pad := 22 - utf8.RuneCountInString(plain); pad > 0 {
		cell += strings.Repeat(" ", pad)
	}
	return cell
}

var flagNameRe = regexp.MustCompile(`(?m)^(\s+)((?:-\w, )?--[\w-]+)`)

// flagColor colors the flag names ("-C, --context") at the start of each pflag usage line.
func flagColor(s string) string {
	return flagNameRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := flagNameRe.FindStringSubmatch(m)
		return sub[1] + ui.Cyan(sub[2])
	})
}

// leadBold makes the first line of a command's description bold.
func leadBold(s string) string {
	first, rest, found := strings.Cut(s, "\n")
	if !found {
		return ui.Bold(first)
	}
	return ui.Bold(first) + "\n" + rest
}
