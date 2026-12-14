package cmd

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yuler/gh-share/embedded"
	"github.com/yuler/gh-share/internal/config"
	"github.com/yuler/gh-share/internal/git"
	"golang.org/x/term"
)

var (
	syncDraft    bool
	syncIfExists bool
	syncYes      bool
	syncPR       bool
)

type syncAction int

const (
	syncActionSkip syncAction = iota
	syncActionCommit
	syncActionPR
)

type syncChange struct {
	Path   string
	Status string // "A" or "M"
	Data   []byte
}

type syncOptions struct {
	Draft       bool
	IfExists    bool
	Yes         bool
	PR          bool
	Interactive bool
	In          io.Reader
	Out         io.Writer
	CreatePR    func(localDir, fullRepo, headBranch, title, body string) (string, error)
}

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Sync embedded templates and assets into your share repository",
	Long: `Checks assets/ and templates/ in your share repository against the current
gh-share version. When updates are found, prompts to commit & push directly
to main, open a pull request, or skip.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.Resolve(repoFlag, dirFlag)
		if err != nil {
			if syncIfExists {
				return nil
			}
			return err
		}

		in := cmd.InOrStdin()
		_, err = runSync(cfg, syncOptions{
			Draft:       syncDraft,
			IfExists:    syncIfExists,
			Yes:         syncYes,
			PR:          syncPR,
			Interactive: isTerminalReader(in),
			In:          in,
			Out:         cmd.OutOrStdout(),
			CreatePR:    git.CreatePR,
		})
		return err
	},
}

func isTerminalReader(r io.Reader) bool {
	if f, ok := r.(*os.File); ok {
		return term.IsTerminal(int(f.Fd()))
	}
	return false
}

func runSync(cfg *config.Config, opts syncOptions) (bool, error) {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.CreatePR == nil {
		opts.CreatePR = git.CreatePR
	}

	gitDir := filepath.Join(cfg.LocalDir, ".git")
	if opts.IfExists {
		if _, err := os.Stat(gitDir); err != nil {
			return false, nil
		}
	} else {
		if err := git.EnsureRepo(cfg.LocalDir, cfg.FullRepo); err != nil {
			return false, err
		}
	}

	if !opts.Draft {
		if err := git.Pull(cfg.LocalDir); err != nil {
			return false, err
		}
	}

	changes, err := diffEmbeddedSyncFiles(cfg.LocalDir, cfg)
	if err != nil {
		return false, fmt.Errorf("failed to inspect templates and assets: %w", err)
	}
	if len(changes) == 0 {
		if !opts.IfExists {
			fmt.Fprintf(opts.Out, "Templates and assets in %s are already up to date.\n", cfg.LocalDir)
		}
		return false, nil
	}

	if opts.Draft {
		if err := applySyncChanges(cfg.LocalDir, changes); err != nil {
			return false, fmt.Errorf("failed to write templates and assets: %w", err)
		}
		fmt.Fprintf(opts.Out, "✨ Updated %d template/asset file(s) in %s (draft mode, not pushed):\n", len(changes), cfg.LocalDir)
		printSyncChanges(opts.Out, changes)
		return true, nil
	}

	action, err := resolveSyncAction(cfg, changes, opts)
	if err != nil {
		return false, err
	}
	if action == syncActionSkip {
		return false, nil
	}

	relPaths := syncChangePaths(changes)
	dirty, err := git.HasDirtyPaths(cfg.LocalDir, relPaths)
	if err != nil {
		return false, err
	}
	if dirty {
		return false, fmt.Errorf("local share repo %s has uncommitted changes in templates/assets; commit or stash them before syncing", cfg.LocalDir)
	}

	commitMsg := syncCommitMessage()
	if action == syncActionPR {
		return applySyncAsPR(cfg, changes, relPaths, commitMsg, opts)
	}

	if err := applySyncChanges(cfg.LocalDir, changes); err != nil {
		return false, fmt.Errorf("failed to write templates and assets: %w", err)
	}
	if err := git.AddPathsAndCommit(cfg.LocalDir, relPaths, commitMsg); err != nil {
		return false, err
	}
	if err := git.Push(cfg.LocalDir); err != nil {
		return false, err
	}
	fmt.Fprintf(opts.Out, "✨ Synced and pushed %d updated template/asset file(s) to %s.\n", len(changes), cfg.FullRepo)
	return true, nil
}

func resolveSyncAction(cfg *config.Config, changes []syncChange, opts syncOptions) (syncAction, error) {
	if opts.PR {
		return syncActionPR, nil
	}
	if opts.Yes {
		return syncActionCommit, nil
	}

	fmt.Fprintf(opts.Out, "📦 Template/asset updates available for %s (%s):\n", cfg.FullRepo, cfg.LocalDir)
	printSyncChanges(opts.Out, changes)

	if !opts.Interactive || opts.In == nil {
		fmt.Fprintf(opts.Out, "   Run 'gh share sync --yes' to commit & push, or 'gh share sync --pr' to open a PR.\n")
		return syncActionSkip, nil
	}

	fmt.Fprintf(opts.Out, "Apply updates? [C]ommit & push / [p]r / [s]kip (default: C): ")
	line, err := bufio.NewReader(opts.In).ReadString('\n')
	if err != nil && err != io.EOF {
		return syncActionSkip, fmt.Errorf("read confirmation: %w", err)
	}

	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "c", "commit", "y", "yes":
		return syncActionCommit, nil
	case "p", "pr":
		return syncActionPR, nil
	case "s", "skip", "n", "no":
		fmt.Fprintf(opts.Out, "Skipped updating templates and assets.\n")
		return syncActionSkip, nil
	default:
		fmt.Fprintf(opts.Out, "Unrecognized choice %q; skipping.\n", strings.TrimSpace(line))
		return syncActionSkip, nil
	}
}

func applySyncAsPR(cfg *config.Config, changes []syncChange, relPaths []string, commitMsg string, opts syncOptions) (bool, error) {
	origBranch, err := git.CurrentBranch(cfg.LocalDir)
	if err != nil {
		return false, err
	}
	branch := fmt.Sprintf("chore/sync-templates-%s", time.Now().UTC().Format("20060102-150405"))
	if err := git.CheckoutNewBranch(cfg.LocalDir, branch); err != nil {
		return false, err
	}
	defer func() {
		if origBranch != "" && origBranch != "HEAD" {
			_ = git.Checkout(cfg.LocalDir, origBranch)
		}
	}()

	if err := applySyncChanges(cfg.LocalDir, changes); err != nil {
		return false, fmt.Errorf("failed to write templates and assets: %w", err)
	}
	if err := git.AddPathsAndCommit(cfg.LocalDir, relPaths, commitMsg); err != nil {
		return false, err
	}
	if err := git.PushBranch(cfg.LocalDir, branch); err != nil {
		return false, err
	}

	body := buildSyncPRBody(changes)
	prURL, err := opts.CreatePR(cfg.LocalDir, cfg.FullRepo, branch, commitMsg, body)
	if err != nil {
		return false, err
	}
	if prURL != "" {
		fmt.Fprintf(opts.Out, "✨ Opened PR to update %d template/asset file(s) in %s: %s\n", len(changes), cfg.FullRepo, prURL)
	} else {
		fmt.Fprintf(opts.Out, "✨ Opened PR to update %d template/asset file(s) in %s (branch %s).\n", len(changes), cfg.FullRepo, branch)
	}
	return true, nil
}

func diffEmbeddedSyncFiles(localDir string, cfg *config.Config) ([]syncChange, error) {
	var changes []syncChange
	err := fs.WalkDir(embedded.Content, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasPrefix(path, "assets/") && !strings.HasPrefix(path, "templates/") {
			return nil
		}

		data, err := fs.ReadFile(embedded.Content, path)
		if err != nil {
			return err
		}

		return appendSyncFileDiff(&changes, localDir, path, data, false)
	})
	if err != nil {
		return nil, err
	}

	page404HTML, err := embedded.RenderSite404(siteCSSHref(cfg))
	if err != nil {
		return nil, err
	}
	if err := appendSyncFileDiff(&changes, localDir, "404.html", page404HTML, false); err != nil {
		return nil, err
	}

	var owner string
	if cfg != nil {
		owner = cfg.Owner
	}
	indexHTML, err := embedded.RenderSiteIndex(owner)
	if err != nil {
		return nil, err
	}
	if err := appendSyncFileDiff(&changes, localDir, "index.html", indexHTML, true); err != nil {
		return nil, err
	}

	workflowYML, err := embedded.SiteSecretScanWorkflow()
	if err != nil {
		return nil, err
	}
	if err := appendSyncFileDiff(&changes, localDir, ".github/workflows/secret-scan.yml", workflowYML, true); err != nil {
		return nil, err
	}

	return changes, nil
}

func appendSyncFileDiff(changes *[]syncChange, localDir, relPath string, data []byte, onlyIfMissing bool) error {
	dst := filepath.Join(localDir, filepath.FromSlash(relPath))
	existing, err := os.ReadFile(dst)
	if os.IsNotExist(err) {
		*changes = append(*changes, syncChange{Path: relPath, Status: "A", Data: data})
		return nil
	}
	if err != nil {
		return err
	}
	if !onlyIfMissing && !bytes.Equal(existing, data) {
		*changes = append(*changes, syncChange{Path: relPath, Status: "M", Data: data})
	}
	return nil
}

func applySyncChanges(localDir string, changes []syncChange) error {
	for _, c := range changes {
		dst := filepath.Join(localDir, filepath.FromSlash(c.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, c.Data, 0644); err != nil {
			return err
		}
	}
	return nil
}

func syncChangePaths(changes []syncChange) []string {
	paths := make([]string, len(changes))
	for i, c := range changes {
		paths[i] = c.Path
	}
	return paths
}

func printSyncChanges(out io.Writer, changes []syncChange) {
	for _, c := range changes {
		fmt.Fprintf(out, "  %s %s\n", c.Status, c.Path)
	}
}

func syncCommitMessage() string {
	v := strings.TrimSpace(Version)
	if v != "" && v != "dev" {
		return fmt.Sprintf("✨ [templates] Sync templates and assets to %s", v)
	}
	return "✨ [templates] Sync templates and assets"
}

func buildSyncPRBody(changes []syncChange) string {
	var b strings.Builder
	b.WriteString("Syncs embedded `assets/` and `templates/` from `gh-share`")
	if v := strings.TrimSpace(Version); v != "" && v != "dev" {
		b.WriteString(" (" + v + ")")
	}
	b.WriteString(".\n\n### Updated files\n")
	for _, c := range changes {
		fmt.Fprintf(&b, "- `%s` (`%s`)\n", c.Path, c.Status)
	}
	return b.String()
}

func init() {
	syncCmd.Flags().BoolVar(&syncDraft, "draft", false, "Update local templates and assets without pulling, committing, or pushing")
	syncCmd.Flags().BoolVar(&syncIfExists, "if-exists", false, "Skip silently if the local share repository does not exist")
	syncCmd.Flags().BoolVarP(&syncYes, "yes", "y", false, "Commit and push updates without confirmation")
	syncCmd.Flags().BoolVar(&syncPR, "pr", false, "Open a pull request instead of pushing directly to the current branch")
	rootCmd.AddCommand(syncCmd)
}
