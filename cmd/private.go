package cmd

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yuler/gh-share/embedded"
	"github.com/yuler/gh-share/internal/config"
	"github.com/yuler/gh-share/internal/crypto"
	"github.com/yuler/gh-share/internal/git"
	"github.com/yuler/gh-share/internal/pages"
	"golang.org/x/term"
)

var (
	privateInitPassword   string
	rotateNewPassword     string
	rotateMasterDraftFlag bool
	privateInitYes        bool
)

var privateCmd = &cobra.Command{
	Use:   "private",
	Short: "Manage private share encryption and master key",
	Long: `Manage client-side AES-256-GCM encryption for private shares.

Private shares use envelope encryption:
  - Each post gets a random 256-bit DEK (#k=<key> in the URL fragment, never sent to GitHub)
  - A master recovery slot wraps the DEK with your derived MasterKey so you never lose access
    even if you switch machines or lose the #k= link.`,
}

var privateInitCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize or restore your local MasterKey from your master password",
	Long: `Derives a 32-byte MasterKey from your master password (PBKDF2-SHA256, 600,000 iterations)
and saves only the derived key (never the plaintext password) to ~/.config/gh-share/master.key (0600).

Run this once per machine. On a new machine, enter the same master password to immediately
restore full CLI access to all existing private shares.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Resolve(repoFlag, dirFlag)
		if err != nil {
			return err
		}

		if crypto.HasSavedMasterKey(cfg.Owner) && !privateInitYes {
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				return fmt.Errorf("MasterKey already exists for %s; pass --yes to reset it", cfg.Owner)
			}
			fmt.Fprintf(os.Stderr, "MasterKey already exists for %s. Reset? [y/N] ", cfg.Owner)
			var ans string
			_, _ = fmt.Fscanln(os.Stdin, &ans)
			if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" {
				fmt.Println("Aborted; existing MasterKey kept.")
				return nil
			}
		}

		pwd := privateInitPassword
		if pwd == "" {
			var err error
			pwd, err = promptPasswordConfirm("Enter master password: ", "Confirm master password: ")
			if err != nil {
				return err
			}
		}

		if len(pwd) < 6 {
			return fmt.Errorf("master password must be at least 6 characters")
		}

		fmt.Printf("🔐 Deriving MasterKey for %s...\n", cfg.Owner)
		mk, err := crypto.DeriveMasterKey(pwd, cfg.Owner)
		if err != nil {
			return err
		}

		if err := crypto.SaveMasterKey(cfg.Owner, mk); err != nil {
			return fmt.Errorf("failed to save master key: %w", err)
		}

		keyPath, _ := crypto.MasterKeyFilePath()
		fmt.Printf("✅ MasterKey saved to %s (0600)\n", keyPath)

		// If local share repo exists, ensure assets/share.js and share.css support decryption
		if _, err := os.Stat(filepath.Join(cfg.LocalDir, ".git")); err == nil {
			updated, err := syncPrivateAssets(cfg.LocalDir)
			if err == nil && updated {
				fmt.Printf("✨ Updated %s/assets/share.js and share.css with private decryption support.\n", cfg.LocalDir)
				fmt.Printf("   (They will be committed automatically on your next 'gh share post --private'.)\n")
			}
		}

		return nil
	},
}

var privateStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Check whether your MasterKey is configured locally",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Resolve(repoFlag, dirFlag)
		if err != nil {
			return err
		}

		keyPath, _ := crypto.MasterKeyFilePath()
		envSet := os.Getenv("GH_SHARE_MASTER_PASSWORD") != ""

		_, err = crypto.LoadMasterKey(cfg.Owner)
		if err != nil {
			fmt.Printf("Owner      : %s\n", cfg.Owner)
			fmt.Printf("MasterKey  : not configured (run 'gh share private init')\n")
			fmt.Printf("Key file   : %s\n", keyPath)
			return nil
		}

		source := keyPath
		if envSet {
			source = "GH_SHARE_MASTER_PASSWORD (env)"
		}
		fmt.Printf("Owner      : %s\n", cfg.Owner)
		fmt.Printf("MasterKey  : configured ✅\n")
		fmt.Printf("Source     : %s\n", source)
		return nil
	},
}

var privateRotateMasterCmd = &cobra.Command{
	Use:   "rotate-master",
	Short: "Rotate your master password across all private shares (keeps #k= links intact)",
	Long: `Re-wraps the master recovery slot of every private share in your repository using a new
master password. Existing #k= links and per-post passwords continue to work unchanged.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Resolve(repoFlag, dirFlag)
		if err != nil {
			return err
		}

		oldMK, err := crypto.LoadMasterKey(cfg.Owner)
		if err != nil {
			return fmt.Errorf("cannot rotate master key: current master key not loaded (%w). Run 'gh share private init' with your current master password first", err)
		}

		if err := git.EnsureRepo(cfg.LocalDir, cfg.FullRepo); err != nil {
			return err
		}
		if !rotateMasterDraftFlag {
			_ = git.Pull(cfg.LocalDir)
		}

		newPwd := rotateNewPassword
		if newPwd == "" {
			newPwd, err = promptPasswordConfirm("Enter NEW master password: ", "Confirm NEW master password: ")
			if err != nil {
				return err
			}
		}
		if len(newPwd) < 6 {
			return fmt.Errorf("master password must be at least 6 characters")
		}

		newMK, err := crypto.DeriveMasterKey(newPwd, cfg.Owner)
		if err != nil {
			return err
		}

		shares, err := pages.ListShares(cfg.LocalDir, cfg.BasePagesURL)
		if err != nil {
			return err
		}

		var updatedPaths []string
		for _, item := range shares {
			if !item.Private {
				continue
			}
			raw, err := os.ReadFile(item.Path)
			if err != nil {
				return err
			}
			htmlStr := string(raw)
			env, ok, err := pages.ParseEncryptedEnvelope(htmlStr)
			if err != nil || !ok || env.MasterSlot == nil {
				continue
			}
			dek, err := crypto.UnwrapDEKWithMaster(env, oldMK)
			if err != nil {
				fmt.Printf("⚠️  Skipping %s: could not unwrap with current master key\n", item.Slug)
				continue
			}
			newSlot, err := crypto.WrapDEKWithMaster(dek, newMK)
			if err != nil {
				return err
			}
			env.MasterSlot = newSlot
			meta := pages.ParsePost(htmlStr)
			footerURL := meta.FooterURL
			if footerURL == "" {
				footerURL = cfg.BasePagesURL
			}
			newDoc, err := pages.BuildPrivateHTML(pages.CreateOptions{
				Title: meta.Title,
				Slug:  item.Slug,
				Date:  meta.Date,
				Theme: meta.Theme,
				Lede:  meta.Lede,
				Tags:  meta.Tags,
			}, footerURL, env)
			if err != nil {
				return err
			}
			if err := os.WriteFile(item.Path, []byte(newDoc), 0644); err != nil {
				return err
			}
			updatedPaths = append(updatedPaths, filepath.Join("s", item.Slug))
		}

		if err := crypto.SaveMasterKey(cfg.Owner, newMK); err != nil {
			return err
		}

		if len(updatedPaths) > 0 && !rotateMasterDraftFlag {
			if err := git.AddPathsAndCommit(cfg.LocalDir, updatedPaths, "🔒 share: rotate master key"); err != nil {
				return err
			}
			if err := git.Push(cfg.LocalDir); err != nil {
				return err
			}
		}

		fmt.Printf("✅ Master key rotated (%d private share(s) updated). All existing #k= links remain valid.\n", len(updatedPaths))
		return nil
	},
}

func promptPassword(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	var line string
	if _, err := fmt.Fscanln(os.Stdin, &line); err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func promptPasswordConfirm(prompt1, prompt2 string) (string, error) {
	p1, err := promptPassword(prompt1)
	if err != nil {
		return "", err
	}
	p2, err := promptPassword(prompt2)
	if err != nil {
		return "", err
	}
	if p1 != p2 {
		return "", fmt.Errorf("passwords do not match")
	}
	return p1, nil
}

// syncPrivateAssets ensures localDir/assets/share.js and share.css contain the latest
// private decryption support. Returns true if files were updated.
func syncPrivateAssets(localDir string) (bool, error) {
	jsPath := filepath.Join(localDir, "assets", "share.js")
	existing, err := os.ReadFile(jsPath)
	if err == nil && strings.Contains(string(existing), "gh-share-encrypted") {
		return false, nil
	}

	assetsDir := filepath.Join(localDir, "assets")
	if err := os.MkdirAll(assetsDir, 0755); err != nil {
		return false, err
	}

	for _, rel := range []string{"assets/share.js", "assets/share.css"} {
		data, err := fs.ReadFile(embedded.Content, rel)
		if err != nil {
			return false, err
		}
		if err := os.WriteFile(filepath.Join(localDir, rel), data, 0644); err != nil {
			return false, err
		}
	}
	return true, nil
}

// resolvePrivateDEK obtains the DEK for an encrypted share using --key, --password, or local MasterKey.
func resolvePrivateDEK(env *crypto.EncryptedEnvelope, owner string, keyFlag string, passwordFlag string) ([]byte, error) {
	if keyFlag != "" {
		dek, err := crypto.DecodeKey(keyFlag)
		if err != nil {
			return nil, fmt.Errorf("invalid --key: %w", err)
		}
		if _, err := crypto.DecryptEnvelope(env, dek); err != nil {
			return nil, fmt.Errorf("--key failed to decrypt this share")
		}
		return dek, nil
	}

	if passwordFlag != "" {
		dek, err := crypto.UnwrapDEKWithPassword(env, passwordFlag)
		if err != nil {
			return nil, fmt.Errorf("--password failed to unlock this share")
		}
		return dek, nil
	}

	mk, err := crypto.LoadMasterKey(owner)
	if err == nil && env.MasterSlot != nil {
		if dek, err := crypto.UnwrapDEKWithMaster(env, mk); err == nil {
			return dek, nil
		}
	}

	return nil, fmt.Errorf("cannot decrypt private share: local MasterKey not available or did not match. Run 'gh share private init', or pass --key / --password")
}

// resolveShareURL returns the full URL for a share, automatically appending #k=<DEK> for
// link-key private shares when the local MasterKey can unwrap the DEK.
func resolveShareURL(basePagesURL, slug, htmlContent, owner string) string {
	base := fmt.Sprintf("%ss/%s/", strings.TrimRight(basePagesURL, "/")+"/", slug)
	env, ok, err := pages.ParseEncryptedEnvelope(htmlContent)
	if err != nil || !ok {
		return base
	}
	// Password-protected shares use clean URLs (without #k=)
	if env.PasswordSlot != nil {
		return base
	}
	mk, err := crypto.LoadMasterKey(owner)
	if err != nil || env.MasterSlot == nil {
		return base
	}
	dek, err := crypto.UnwrapDEKWithMaster(env, mk)
	if err != nil {
		return base
	}
	return base + "#k=" + crypto.EncodeKey(dek)
}

func init() {
	privateInitCmd.Flags().StringVar(&privateInitPassword, "password", "", "Master password (non-interactive; omit to prompt securely)")
	privateInitCmd.Flags().BoolVarP(&privateInitYes, "yes", "y", false, "Reset an existing MasterKey without confirmation")
	privateRotateMasterCmd.Flags().StringVar(&rotateNewPassword, "new-password", "", "New master password (non-interactive; omit to prompt securely)")
	privateRotateMasterCmd.Flags().BoolVar(&rotateMasterDraftFlag, "draft", false, "Update local files without committing or pushing")

	privateCmd.AddCommand(privateInitCmd)
	privateCmd.AddCommand(privateStatusCmd)
	privateCmd.AddCommand(privateRotateMasterCmd)
	rootCmd.AddCommand(privateCmd)
}
