package cmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/atotto/clipboard"
	"github.com/spf13/cobra"
	"github.com/yuler/gh-share/internal/config"
	"github.com/yuler/gh-share/internal/crypto"
	"github.com/yuler/gh-share/internal/git"
	"github.com/yuler/gh-share/internal/pages"
)

var (
	postTitle    string
	postSlug     string
	postType     string
	postTheme    string
	postLede     string
	postTags     []string
	postLang     string
	postOpen     bool
	postCopy     bool
	postDraft    bool
	postPrivate  bool
	postPassword string
)

var postCmd = &cobra.Command{
	Use:     "post [file or text]",
	Aliases: []string{"create", "publish"},
	Short:   "Publish a new share (note, chat, code, or media)",
	Long: `Creates a new share under s/<YYYY-MM-DD-slug>/, commits, pushes, and returns the public URL.

Examples:
  gh share post snippet.go --title "Go routine worker"
  gh share post chat.html --type chat --title "Architecture discussion"
  gh share post --title "Quick thought" "Here is a note..."
  echo "# Markdown note" | gh share post --title "Product Spec"`,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Resolve(repoFlag, dirFlag)
		if err != nil {
			return err
		}

		var content string
		var sourceFile string
		var detectedLang string

		if len(args) > 0 {
			input := args[0]
			if info, err := os.Stat(input); err == nil && !info.IsDir() {
				sourceFile = input
				data, err := os.ReadFile(input)
				if err != nil {
					return fmt.Errorf("failed to read file %s: %w", input, err)
				}
				content = string(data)

				ext := strings.ToLower(filepath.Ext(input))
				if postTitle == "" {
					base := filepath.Base(input)
					postTitle = strings.TrimSuffix(base, ext)
				}

				if postType == "" {
					switch ext {
					case ".html", ".htm":
						postType = "raw"
					case ".md", ".markdown", ".txt":
						postType = "note"
					case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".mp4":
						postType = "media"
					default:
						postType = "code"
						detectedLang = strings.TrimPrefix(ext, ".")
					}
				}
			} else {
				content = input
			}
		} else {
			// Read from stdin
			stat, _ := os.Stdin.Stat()
			if (stat.Mode() & os.ModeCharDevice) == 0 {
				bytes, err := io.ReadAll(os.Stdin)
				if err != nil {
					return fmt.Errorf("failed to read from stdin: %w", err)
				}
				content = string(bytes)
			}
		}

		if strings.TrimSpace(content) == "" && postType != "media" {
			return fmt.Errorf("no content provided. Pass a file path, text string, or pipe via stdin")
		}

		if postTitle == "" {
			// Try first line of content
			firstLine := strings.TrimSpace(strings.Split(content, "\n")[0])
			firstLine = strings.TrimPrefix(firstLine, "# ")
			if len(firstLine) > 0 && len(firstLine) < 60 {
				postTitle = firstLine
			} else {
				postTitle = "Share " + postType
			}
		}

		if postType == "" {
			postType = "note"
		}

		if postLang == "" && detectedLang != "" {
			postLang = detectedLang
		}

		// Ensure local repo exists and is up to date
		if err := git.EnsureRepo(cfg.LocalDir, cfg.FullRepo); err != nil {
			return err
		}
		if !postDraft {
			_ = git.Pull(cfg.LocalDir)
		}

		isPrivate := postPrivate || postPassword != ""

		// Determine slug
		slug := postSlug
		if slug == "" {
			if isPrivate {
				slug, err = pages.GenerateRandomSlug()
				if err != nil {
					return err
				}
			} else {
				slug = pages.GenerateSlug(postTitle)
			}
		} else if err := validateSlug(slug); err != nil {
			return err
		}

		targetDir := filepath.Join(cfg.LocalDir, "s", slug)
		if _, err := os.Stat(targetDir); err == nil && postSlug == "" {
			// Suffix with incremental counter if slug collision
			for i := 2; i < 100; i++ {
				altSlug := fmt.Sprintf("%s-%d", slug, i)
				altDir := filepath.Join(cfg.LocalDir, "s", altSlug)
				if _, err := os.Stat(altDir); os.IsNotExist(err) {
					slug = altSlug
					targetDir = altDir
					break
				}
			}
		}

		if err := os.MkdirAll(targetDir, 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", targetDir, err)
		}

		var dek []byte
		var masterKey []byte
		if isPrivate {
			var mkErr error
			masterKey, mkErr = crypto.LoadMasterKey(cfg.Owner)
			if mkErr != nil && postPassword == "" {
				return fmt.Errorf("master key not initialized for %s. Run 'gh share private init' first (or pass --password / set GH_SHARE_MASTER_PASSWORD)", cfg.Owner)
			}
			dek, err = crypto.GenerateDEK()
			if err != nil {
				return err
			}
		}

		// If media file, copy (or encrypt for private shares) into targetDir
		if postType == "media" && sourceFile != "" {
			inputData, err := os.ReadFile(sourceFile)
			if err != nil {
				return err
			}
			if isPrivate {
				encData, err := crypto.EncryptMedia(dek, inputData)
				if err != nil {
					return fmt.Errorf("failed to encrypt media %s: %w", sourceFile, err)
				}
				encName, err := pages.GenerateRandomMediaFilename()
				if err != nil {
					return err
				}
				destFile := filepath.Join(targetDir, encName)
				if err := os.WriteFile(destFile, encData, 0644); err != nil {
					return err
				}
				content = pages.BuildPrivateMediaHTML("./"+encName, pages.MediaMIME(sourceFile), postTitle)
			} else {
				destFile := filepath.Join(targetDir, filepath.Base(sourceFile))
				if err := os.WriteFile(destFile, inputData, 0644); err != nil {
					return err
				}
				relName := "./" + filepath.Base(sourceFile)
				ext := strings.ToLower(filepath.Ext(sourceFile))
				content = pages.BuildPublicMediaHTML(relName, ext, postTitle)
			}
		}

		opts := pages.CreateOptions{
			Title:    postTitle,
			Slug:     slug,
			Type:     postType,
			Theme:    postTheme,
			Lede:     postLede,
			Tags:     postTags,
			CodeLang: postLang,
			CodeFile: filepath.Base(sourceFile),
		}

		assetsChanged, err := syncPrivateAssets(cfg.LocalDir)
		if err != nil {
			return fmt.Errorf("failed to sync share assets: %w", err)
		}

		var htmlContent string
		if isPrivate {
			var bodyHTML string
			if postType == "raw" {
				bodyHTML = content
			} else {
				bodyHTML, err = pages.RenderBodyHTML(content, postType, postLang, filepath.Base(sourceFile))
				if err != nil {
					return fmt.Errorf("failed to render content: %w", err)
				}
			}
			payloadBytes, err := pages.MarshalPrivatePayload(pages.PrivatePayload{
				Title: postTitle,
				Lede:  postLede,
				Tags:  postTags,
				Body:  bodyHTML,
			})
			if err != nil {
				return fmt.Errorf("failed to marshal private payload: %w", err)
			}
			env, err := crypto.BuildEnvelope(payloadBytes, dek, cfg.Owner, masterKey, postPassword)
			if err != nil {
				return fmt.Errorf("failed to encrypt content: %w", err)
			}
			htmlContent, err = pages.BuildPrivateHTML(opts, cfg.BasePagesURL, env)
			if err != nil {
				return fmt.Errorf("failed to build private HTML: %w", err)
			}
		} else {
			htmlContent, err = pages.BuildHTML(content, opts, cfg.BasePagesURL)
			if err != nil {
				return fmt.Errorf("failed to build HTML: %w", err)
			}
		}

		indexPath := filepath.Join(targetDir, "index.html")
		if err := os.WriteFile(indexPath, []byte(htmlContent), 0644); err != nil {
			return fmt.Errorf("failed to write %s: %w", indexPath, err)
		}

		shareURL := fmt.Sprintf("%ss/%s/", strings.TrimRight(cfg.BasePagesURL, "/")+"/", slug)
		if isPrivate && postPassword == "" {
			shareURL += "#k=" + crypto.EncodeKey(dek)
		}

		if !postDraft {
			paths := commitPaths(slug, isPrivate || assetsChanged)
			commitMsg := fmt.Sprintf("📝 share: %s", postTitle)
			if isPrivate {
				commitMsg = "🔒 share: private post"
			}
			if err := git.AddPathsAndCommit(cfg.LocalDir, paths, commitMsg); err != nil {
				return err
			}
			if err := git.Push(cfg.LocalDir); err != nil {
				return err
			}
		}

		if isPrivate {
			fmt.Printf("\n🔒 Private share published successfully!\n")
		} else {
			fmt.Printf("\n✨ Share published successfully!\n")
		}
		fmt.Printf("🔗 URL   : %s\n", shareURL)
		fmt.Printf("📁 Slug  : %s\n", slug)
		fmt.Printf("📄 Type  : %s\n", postType)
		if isPrivate {
			if postPassword != "" {
				if len(masterKey) > 0 {
					fmt.Printf("🔐 Unlock: password (or owner master password)\n")
				} else {
					fmt.Printf("🔐 Unlock: password only (run 'gh share private init' to enable master recovery)\n")
				}
			} else {
				fmt.Printf("🔐 Unlock: link key (#k=...) or owner master password\n")
			}
		}
		fmt.Println()

		if postCopy {
			if err := clipboard.WriteAll(shareURL); err == nil {
				fmt.Println("📋 URL copied to clipboard.")
			}
		}

		if postOpen {
			openBrowser(shareURL)
		}

		return nil
	},
}

// commitPaths lists what a post commits. Private posts always include assets/: they may
// have been synced earlier (e.g. by `private init`) and still be uncommitted, and
// staging an unchanged path is a no-op.
func commitPaths(slug string, private bool) []string {
	paths := []string{filepath.Join("s", slug)}
	if private {
		paths = append(paths, "assets")
	}
	return paths
}

func openBrowser(url string) {
	_ = exec.Command("xdg-open", url).Start()
}

func init() {
	postCmd.Flags().StringVarP(&postTitle, "title", "t", "", "Title of the share")
	postCmd.Flags().StringVarP(&postSlug, "slug", "s", "", "Custom slug (ASCII English kebab; default: YYYY-MM-DD-<title>, or random for private)")
	postCmd.Flags().StringVar(&postType, "type", "", "Type: note, chat, code, media, or raw")
	postCmd.Flags().StringVar(&postTheme, "theme", "", "Theme: paper, dark, terminal")
	postCmd.Flags().StringVar(&postLede, "lede", "", "Subtitle / summary lede")
	postCmd.Flags().StringSliceVar(&postTags, "tag", nil, "Tags for the share (comma-separated or repeated)")
	postCmd.Flags().StringVar(&postLang, "code-lang", "", "Language for code block syntax highlighting")
	postCmd.Flags().BoolVarP(&postOpen, "open", "o", false, "Open URL in browser after publish")
	postCmd.Flags().BoolVarP(&postCopy, "copy", "c", false, "Copy URL to clipboard after publish")
	postCmd.Flags().BoolVar(&postDraft, "draft", false, "Create local file without committing or pushing")
	postCmd.Flags().BoolVarP(&postPrivate, "private", "p", false, "Encrypt share content client-side (AES-256-GCM with #k= link key + master recovery)")
	postCmd.Flags().StringVar(&postPassword, "password", "", "Encrypt share content with a password (implies --private)")

	rootCmd.AddCommand(postCmd)
}
