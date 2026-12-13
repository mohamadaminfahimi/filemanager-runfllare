package cmd

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/afero"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	lumberjack "gopkg.in/natefinch/lumberjack.v2"

	"github.com/B3llo/the-filebrowser/auth"
	"github.com/B3llo/the-filebrowser/diskcache"
	fberrors "github.com/B3llo/the-filebrowser/errors"
	"github.com/B3llo/the-filebrowser/files"
	"github.com/B3llo/the-filebrowser/frontend"
	fbhttp "github.com/B3llo/the-filebrowser/http"
	"github.com/B3llo/the-filebrowser/img"
	"github.com/B3llo/the-filebrowser/settings"
	"github.com/B3llo/the-filebrowser/storage"
	"github.com/B3llo/the-filebrowser/users"
	"github.com/B3llo/the-filebrowser/video"
)

var (
	flagNamesMigrations = map[string]string{
		"file-mode":                        "fileMode",
		"dir-mode":                         "dirMode",
		"hide-login-button":                "hideLoginButton",
		"create-user-dir":                  "createUserDir",
		"minimum-password-length":          "minimumPasswordLength",
		"socket-perm":                      "socketPerm",
		"disable-thumbnails":               "disableThumbnails",
		"disable-preview-resize":           "disablePreviewResize",
		"disable-exec":                     "disableExec",
		"disable-type-detection-by-header": "disableTypeDetectionByHeader",
		"img-processors":                   "imageProcessors",
		"cache-dir":                        "cacheDir",
		"redis-cache-url":                  "redisCacheUrl",
		"token-expiration-time":            "tokenExpirationTime",
		"baseurl":                          "baseURL",
	}

	warnedFlags = map[string]bool{}
)

// TODO(remove): remove after July 2026.
func migrateFlagNames(_ *pflag.FlagSet, name string) pflag.NormalizedName {
	if newName, ok := flagNamesMigrations[name]; ok {

		if !warnedFlags[name] {
			warnedFlags[name] = true
			log.Printf("DEPRECATION NOTICE: Flag --%s has been deprecated, use --%s instead\n", name, newName)
		}

		name = newName
	}

	return pflag.NormalizedName(name)
}

func init() {
	rootCmd.SilenceUsage = true
	rootCmd.SetGlobalNormalizationFunc(migrateFlagNames)

	cobra.MousetrapHelpText = ""

	rootCmd.SetVersionTemplate("File Browser version {{printf \"%s\" .Version}}\n")

	// Flags available across the whole program
	persistent := rootCmd.PersistentFlags()
	persistent.StringP("config", "c", "", "config file path")
	persistent.StringP("database", "d", "./filebrowser.db", "database path")

	// Runtime flags for the root command
	flags := rootCmd.Flags()
	flags.Bool("noauth", false, "use the noauth auther when using quick setup")
	flags.String("username", "admin", "username for the first user when using quick setup")
	flags.String("password", "", "hashed password for the first user when using quick setup")
	flags.Uint32("socketPerm", 0666, "unix socket file permissions")
	flags.String("cacheDir", "", "file cache directory (disabled if empty)")
	flags.String("redisCacheUrl", "", "redis cache URL (for multi-instance deployments), e.g. redis://user:pass@host:port")
	flags.Int("imageProcessors", 4, "image processors count")
	flags.String("ffmpegPath", "", "path to ffmpeg binary (autodetected via PATH if empty)")
	flags.Int("videoProcessors", 1, "concurrent ffmpeg video thumbnail extractions")
	flags.Duration("videoThumbnailTimeout", 15*time.Second, "max time allowed per ffmpeg thumbnail extraction")
	flags.String("owner", "", "run server under this OS user[:group] or uid[:gid] (e.g. www-data, 33:33)")
	flags.String("fileOwner", "", "ownership policy for newly created/replaced files: none, inherit, or user[:group]/uid[:gid]")
	flags.String("chownAllowedOwners", "", "comma-separated allowlist of users/groups or uid[:gid] allowed for chown (defaults to non-root OS accounts)")
	flags.Bool("chownAllowRoot", false, "allow changing ownership to uid/gid 0 (unsafe, disabled by default)")
	flags.Bool("chownWorker", true, "spawn isolated ownership worker when starting as root and dropping privileges")
	addServerFlags(flags)
}

// addServerFlags adds server related flags to the given FlagSet. These flags are available
// in both the root command, config set and config init commands.
func addServerFlags(flags *pflag.FlagSet) {
	flags.StringP("address", "a", "127.0.0.1", "address to listen on")
	flags.StringP("log", "l", "stdout", "log output")
	flags.StringP("port", "p", "8080", "port to listen on")
	flags.StringP("cert", "t", "", "tls certificate")
	flags.StringP("key", "k", "", "tls key")
	flags.StringP("root", "r", ".", "root to prepend to relative paths")
	flags.String("socket", "", "socket to listen to (cannot be used with address, port, cert nor key flags)")
	flags.StringP("baseURL", "b", "", "base url")
	flags.String("tokenExpirationTime", "2h", "user session timeout")
	flags.Bool("disableThumbnails", false, "disable image thumbnails")
	flags.Bool("disablePreviewResize", false, "disable resize of image previews")
	flags.Bool("disableVideoThumbnails", false, "disable ffmpeg-based video thumbnails")
	flags.Bool("disableExec", true, "disables Command Runner feature")
	flags.Bool("disableTypeDetectionByHeader", false, "disables type detection by reading file headers")
	flags.Bool("disableImageResolutionCalc", false, "disables image resolution calculation by reading image files")
	flags.Bool("followExternalSymlinks", false, "follow symlinks whose target is outside the user scope (unsafe)")
	flags.String("storageQuota", "", "default storage quota per scope (e.g. 5GB, 512MiB; 0 for unlimited)")
}

var rootCmd = &cobra.Command{
	Use:   "filebrowser",
	Short: "A stylish web-based file browser",
	Long: `File Browser CLI lets you create the database to use with File Browser,
manage your users and all the configurations without accessing the
web interface.

If you've never run File Browser, you'll need to have a database for
it. Don't worry: you don't need to setup a separate database server.
We're using Bolt DB which is a single file database and all managed
by ourselves.

For this command, all flags are available as environmental variables,
except for "--config", which specifies the configuration file to use.
The environment variables are prefixed by "FB_" followed by the flag name in
UPPER_SNAKE_CASE. For example, the flag "--disablePreviewResize" is available
as FB_DISABLE_PREVIEW_RESIZE.

If "--config" is not specified, File Browser will look for a configuration
file named .filebrowser.{json, toml, yaml, yml} in the following directories:

- ./
- $HOME/
- /etc/filebrowser/

**Note:** Only the options listed below can be set via the config file or
environment variables. Other configuration options live exclusively in the
database and so they must be set by the "config set" or "config
import" commands.

The precedence of the configuration values are as follows:

- Flags
- Environment variables
- Configuration file
- Database values
- Defaults

Also, if the database path doesn't exist, File Browser will enter into
the quick setup mode and a new database will be bootstrapped and a new
user created with the credentials from options "username" and "password".`,
	RunE: withViperAndStore(func(_ *cobra.Command, _ []string, v *viper.Viper, st *store) error {
		configuredOwner, err := resolveConfiguredOwner(v)
		if err != nil {
			return err
		}
		if err := validateProcessOwner(configuredOwner); err != nil {
			return err
		}

		if needsQuickSetup(st.databaseExisted, st.Storage) {
			err := quickSetup(v, st.Storage)
			if err != nil {
				return err
			}
		}

		// build img service
		imgWorkersCount := v.GetInt("imageProcessors")
		if imgWorkersCount < 1 {
			return errors.New("image resize workers count could not be < 1")
		}
		imageService := img.New(imgWorkersCount)

		var fileCache diskcache.Interface = diskcache.NewNoOp()
		cacheDir := v.GetString("cacheDir")
		if cacheDir != "" {
			if err := os.MkdirAll(cacheDir, 0700); err != nil {
				return fmt.Errorf("can't make directory %s: %w", cacheDir, err)
			}
			fileCache = diskcache.New(afero.NewOsFs(), cacheDir)
		}

		redisCacheURL := v.GetString("redisCacheUrl")
		uploadCache, err := fbhttp.NewUploadCache(redisCacheURL)
		if err != nil {
			return fmt.Errorf("failed to initialize upload cache: %w", err)
		}

		// Avatars are user data, not a regenerable cache, so unlike the thumbnail
		// fileCache above they must always persist regardless of "cacheDir" being set.
		databasePath, err := filepath.Abs(v.GetString("database"))
		if err != nil {
			return err
		}
		avatarsDir := filepath.Join(filepath.Dir(databasePath), "avatars")
		if err := os.MkdirAll(avatarsDir, 0700); err != nil {
			return fmt.Errorf("can't make directory %s: %w", avatarsDir, err)
		}
		avatarStore := diskcache.New(afero.NewOsFs(), avatarsDir)

		server, err := getServerSettings(v, st.Storage)
		if err != nil {
			return err
		}
		setupLog(server.Log)

		root, err := filepath.Abs(server.Root)
		if err != nil {
			return err
		}
		server.Root = root

		if err := ensureServerRoot(server.Root, server.FileOwnerPolicy); err != nil {
			log.Printf("WARNING: could not ensure server root %s exists: %v", server.Root, err)
		}

		allowedOwnersRaw := resolveChownAllowedOwners(v)
		allowRoot := resolveChownAllowRoot(v)
		allowlist, err := files.ParseChownAllowlist(allowedOwnersRaw, allowRoot, configuredOwner, server.FileOwner)
		if err != nil {
			return err
		}
		server.ChownAllowlist = allowlist

		if resolveChownWorkerEnabled(v) && os.Geteuid() == 0 && configuredOwner != "" {
			ownerTarget, oerr := files.ResolveOwnerSpec(configuredOwner)
			if oerr == nil && ownerTarget != nil && ownerTarget.UID != 0 {
				workerExec, werr := files.StartChownWorker("", server.Root, allowedOwnersRaw, allowRoot, allowlist, configuredOwner, server.FileOwner)
				if werr != nil {
					log.Printf("WARNING: could not start isolated ownership worker: %v", werr)
				} else {
					server.ChownExecutor = workerExec
					defer workerExec.Close()
					log.Printf("Started isolated ownership worker scoped to %s (allowRoot=%v)", server.Root, allowRoot)
				}
			}
		}
		if server.ChownExecutor == nil {
			server.ChownExecutor = files.NewDirectChownExecutor(allowlist)
		}

		adr := server.Address + ":" + server.Port

		var listener net.Listener

		switch {
		case server.Socket != "":
			listener, err = net.Listen("unix", server.Socket)
			if err != nil {
				return err
			}
			socketPerm := v.GetUint32("socketPerm")
			err = os.Chmod(server.Socket, os.FileMode(socketPerm))
			if err != nil {
				return err
			}
		case server.TLSKey != "" && server.TLSCert != "":
			cer, err := tls.LoadX509KeyPair(server.TLSCert, server.TLSKey)
			if err != nil {
				return err
			}
			listener, err = tls.Listen("tcp", adr, &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{cer}},
			)
			if err != nil {
				return err
			}
		default:
			listener, err = net.Listen("tcp", adr)
			if err != nil {
				return err
			}
		}

		assetsFs, err := fs.Sub(frontend.Assets(), "dist")
		if err != nil {
			panic(err)
		}

		// build video service; ffmpeg absence degrades gracefully to raw video
		// streaming + client-side frame capture, it never blocks startup.
		ffmpegPath := video.Detect(v.GetString("ffmpegPath"))
		if server.EnableVideoThumbnails && ffmpegPath == "" {
			log.Println("WARNING: video thumbnails enabled but ffmpeg was not found — " +
				"disabling video thumbnail generation (raw stream + client-side capture will be used instead)")
			server.EnableVideoThumbnails = false
		}
		videoWorkersCount := v.GetInt("videoProcessors")
		if videoWorkersCount < 1 {
			return errors.New("video processors count could not be < 1")
		}
		videoService := video.New(ffmpegPath, videoWorkersCount, v.GetDuration("videoThumbnailTimeout"))

		handler, err := fbhttp.NewHandler(imageService, fileCache, avatarStore, uploadCache, videoService, st.Storage, server, assetsFs)
		if err != nil {
			return err
		}

		defer listener.Close()

		var logFile string
		if server.Log != "" && server.Log != "stdout" && server.Log != "stderr" {
			logFile = server.Log
		}
		if err := applyProcessOwner(
			configuredOwner,
			[]string{databasePath, server.Socket, logFile},
			[]string{avatarsDir, cacheDir},
		); err != nil {
			return err
		}

		log.Println("Listening on", listener.Addr().String())
		srv := &http.Server{
			Handler:           handler,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      5 * time.Minute,
			IdleTimeout:       120 * time.Second,
			ReadHeaderTimeout: 60 * time.Second,
		}

		go func() {
			if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
				log.Fatalf("HTTP server error: %v", err)
			}

			log.Println("Stopped serving new connections.")
		}()

		sigc := make(chan os.Signal, 1)
		signal.Notify(sigc,
			os.Interrupt,
			syscall.SIGHUP,
			syscall.SIGINT,
			syscall.SIGTERM,
			syscall.SIGQUIT,
		)
		sig := <-sigc
		log.Println("Got signal:", sig)

		shutdownCtx, shutdownRelease := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownRelease()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Fatalf("HTTP shutdown error: %v", err)
		}
		log.Println("Graceful shutdown complete.")

		return nil
	}, storeOptions{allowsNoDatabase: true}),
}

func getServerSettings(v *viper.Viper, st *storage.Storage) (*settings.Server, error) {
	server, err := st.Settings.GetServer()
	if err != nil {
		return nil, err
	}

	isSocketSet := false
	isAddrSet := false

	if v.IsSet("address") {
		server.Address = v.GetString("address")
		isAddrSet = true
	}

	if v.IsSet("log") {
		server.Log = v.GetString("log")
	}

	if v.IsSet("port") {
		server.Port = v.GetString("port")
		isAddrSet = true
	}

	if v.IsSet("cert") {
		server.TLSCert = v.GetString("cert")
		isAddrSet = true
	}

	if v.IsSet("key") {
		server.TLSKey = v.GetString("key")
		isAddrSet = true
	}

	if v.IsSet("root") {
		server.Root = v.GetString("root")
	}

	if v.IsSet("socket") {
		server.Socket = v.GetString("socket")
		isSocketSet = true
	}

	if v.IsSet("baseURL") {
		server.BaseURL = v.GetString("baseURL")
		// TODO(remove): remove after July 2026.
	} else if v := os.Getenv("FB_BASEURL"); v != "" {
		log.Println("DEPRECATION NOTICE: Environment variable FB_BASEURL has been deprecated, use FB_BASE_URL instead")
		server.BaseURL = v
	}

	if v.IsSet("tokenExpirationTime") {
		server.TokenExpirationTime = v.GetString("tokenExpirationTime")
	}

	if v.IsSet("disableThumbnails") {
		server.EnableThumbnails = !v.GetBool("disableThumbnails")
	}

	if v.IsSet("disablePreviewResize") {
		server.ResizePreview = !v.GetBool("disablePreviewResize")
	}

	if v.IsSet("disableVideoThumbnails") {
		server.EnableVideoThumbnails = !v.GetBool("disableVideoThumbnails")
	}

	if v.IsSet("disableTypeDetectionByHeader") {
		server.TypeDetectionByHeader = !v.GetBool("disableTypeDetectionByHeader")
	}

	if v.IsSet("disableImageResolutionCalc") {
		server.ImageResolutionCal = !v.GetBool("disableImageResolutionCalc")
	}

	if v.IsSet("disableExec") {
		server.EnableExec = !v.GetBool("disableExec")
	}

	if v.IsSet("followExternalSymlinks") {
		server.FollowExternalSymlinks = v.GetBool("followExternalSymlinks")
	}

	if v.IsSet("storageQuota") {
		q, err := settings.ParseByteSize(v.GetString("storageQuota"))
		if err != nil {
			return nil, fmt.Errorf("invalid storageQuota: %w", err)
		}
		server.StorageQuota = q
	}

	if fileOwner := resolveConfiguredFileOwner(v); fileOwner != "" {
		server.FileOwner = fileOwner
	}
	policy, err := files.ParseFileOwnerPolicy(server.FileOwner)
	if err != nil {
		return nil, err
	}
	server.FileOwnerPolicy = policy
	if policy.ShouldEnforce() {
		log.Printf("Configured file ownership policy: mode=%s (%s)", policy.Mode, policy.Label)
	}

	if isAddrSet && isSocketSet {
		return nil, errors.New("--socket flag cannot be used with --address, --port, --key nor --cert")
	}

	// Do not use saved Socket if address was manually set.
	if isAddrSet && server.Socket != "" {
		server.Socket = ""
	}

	if server.EnableExec {
		log.Println("WARNING: Command Runner feature enabled!")
		log.Println("WARNING: This feature has known security vulnerabilities and should not")
		log.Println("WARNING: you fully understand the risks involved. For more information")
		log.Println("WARNING: read https://github.com/filebrowser/filebrowser/issues/5199")
	}

	if server.FollowExternalSymlinks {
		log.Println("WARNING: Following external symlinks enabled!")
		log.Println("WARNING: Symlinks pointing outside a user's scope will be followed,")
		log.Println("WARNING: which can expose files outside that scope. Only enable this if")
		log.Println("WARNING: you fully understand and trust the contents of every user scope.")
	}

	return server, nil
}

func setupLog(logMethod string) {
	switch logMethod {
	case "stdout":
		log.SetOutput(os.Stdout)
	case "stderr":
		log.SetOutput(os.Stderr)
	case "":
		log.SetOutput(io.Discard)
	default:
		log.SetOutput(&lumberjack.Logger{
			Filename:   logMethod,
			MaxSize:    100,
			MaxAge:     14,
			MaxBackups: 10,
		})
	}
}

func quickSetup(v *viper.Viper, s *storage.Storage) error {
	log.Println("Performing quick setup")

	set := &settings.Settings{
		Key:                   generateKey(),
		Signup:                false,
		HideLoginButton:       true,
		CreateUserDir:         false,
		MinimumPasswordLength: settings.DefaultMinimumPasswordLength,
		UserHomeBasePath:      settings.DefaultUsersHomeBasePath,
		Defaults: settings.UserDefaults{
			Scope:                 ".",
			Locale:                "en",
			SingleClick:           false,
			RedirectAfterCopyMove: true,
			AceEditorTheme:        v.GetString("defaults.aceEditorTheme"),
			Perm: users.Permissions{
				Admin:    false,
				Execute:  true,
				Create:   true,
				Rename:   true,
				Modify:   true,
				Delete:   true,
				Share:    true,
				Download: true,
			},
		},
		AuthMethod: "",
		Branding:   settings.Branding{},
		Tus: settings.Tus{
			ChunkSize:  settings.DefaultTusChunkSize,
			RetryCount: settings.DefaultTusRetryCount,
		},
		Commands: nil,
		Shell:    nil,
		Rules:    nil,
		Trash: settings.Trash{
			Enabled:       settings.DefaultTrashEnabled,
			RetentionDays: settings.DefaultTrashRetentionDays,
		},
	}

	var err error
	if v.GetBool("noauth") {
		set.AuthMethod = auth.MethodNoAuth
		err = s.Auth.Save(&auth.NoAuth{})
	} else {
		set.AuthMethod = auth.MethodJSONAuth
		err = s.Auth.Save(&auth.JSONAuth{})
	}
	if err != nil {
		return err
	}

	err = s.Settings.Save(set)
	if err != nil {
		return err
	}

	ser := &settings.Server{
		BaseURL:                v.GetString("baseURL"),
		Port:                   v.GetString("port"),
		Log:                    v.GetString("log"),
		TLSKey:                 v.GetString("key"),
		TLSCert:                v.GetString("cert"),
		Address:                v.GetString("address"),
		Root:                   v.GetString("root"),
		TokenExpirationTime:    v.GetString("tokenExpirationTime"),
		EnableThumbnails:       !v.GetBool("disableThumbnails"),
		ResizePreview:          !v.GetBool("disablePreviewResize"),
		EnableVideoThumbnails:  !v.GetBool("disableVideoThumbnails"),
		EnableExec:             !v.GetBool("disableExec"),
		TypeDetectionByHeader:  !v.GetBool("disableTypeDetectionByHeader"),
		ImageResolutionCal:     !v.GetBool("disableImageResolutionCalc"),
		FollowExternalSymlinks: v.GetBool("followExternalSymlinks"),
	}

	err = s.Settings.SaveServer(ser)
	if err != nil {
		return err
	}

	username := v.GetString("username")
	password := v.GetString("password")

	if password == "" {
		var pwd string
		pwd, err = users.RandomPwd(set.MinimumPasswordLength)
		if err != nil {
			return err
		}

		log.Printf("User '%s' initialized with randomly generated password: %s\n", username, pwd)
		password, err = users.ValidateAndHashPwd(pwd, set.MinimumPasswordLength)
		if err != nil {
			return err
		}
	} else {
		log.Printf("User '%s' initialize wth user-provided password\n", username)
	}

	if username == "" || password == "" {
		log.Fatal("username and password cannot be empty during quick setup")
	}

	user := &users.User{
		Username:     username,
		Password:     password,
		LockPassword: false,
	}

	set.Defaults.Apply(user)
	user.Perm.Admin = true

	return s.Users.Save(user)
}

func needsQuickSetup(databaseExisted bool, st *storage.Storage) bool {
	if !databaseExisted {
		return true
	}
	if _, err := st.Settings.Get(); errors.Is(err, fberrors.ErrNotExist) {
		return true
	}
	if _, err := st.Settings.GetServer(); errors.Is(err, fberrors.ErrNotExist) {
		return true
	}
	return false
}

func ensureServerRoot(rootPath string, policy *files.FileOwnerPolicy) error {
	if rootPath == "" {
		return nil
	}
	if _, err := os.Stat(rootPath); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(rootPath)
	base := filepath.Base(rootPath)
	var fs afero.Fs = afero.NewBasePathFs(afero.NewOsFs(), parent)
	fs = files.WrapOwnership(fs, policy)
	return fs.MkdirAll("/"+base, 0o755)
}

func resolveConfiguredOwner(v *viper.Viper) (string, error) {
	if owner := strings.TrimSpace(v.GetString("owner")); owner != "" {
		return owner, nil
	}
	fbUID := strings.TrimSpace(os.Getenv("FB_UID"))
	fbGID := strings.TrimSpace(os.Getenv("FB_GID"))
	if fbUID == "" && fbGID != "" {
		return "", errors.New("FB_GID cannot be set without FB_UID")
	}
	if fbUID != "" && fbGID != "" {
		return fbUID + ":" + fbGID, nil
	}
	if fbUID != "" {
		return fbUID, nil
	}
	if owner := strings.TrimSpace(os.Getenv("OWNER")); owner != "" {
		return owner, nil
	}
	puid := strings.TrimSpace(os.Getenv("PUID"))
	pgid := strings.TrimSpace(os.Getenv("PGID"))
	if puid == "" && pgid != "" {
		return "", errors.New("PGID cannot be set without PUID")
	}
	if puid != "" && pgid != "" {
		return puid + ":" + pgid, nil
	}
	return puid, nil
}

func resolveConfiguredFileOwner(v *viper.Viper) string {
	if fo := strings.TrimSpace(v.GetString("fileOwner")); fo != "" {
		return fo
	}
	return strings.TrimSpace(os.Getenv("FB_FILE_OWNER"))
}

func resolveChownAllowedOwners(v *viper.Viper) string {
	if raw := strings.TrimSpace(v.GetString("chownAllowedOwners")); raw != "" {
		return raw
	}
	return strings.TrimSpace(os.Getenv("FB_CHOWN_ALLOWED_OWNERS"))
}

func resolveChownAllowRoot(v *viper.Viper) bool {
	if v.IsSet("chownAllowRoot") {
		return v.GetBool("chownAllowRoot")
	}
	raw := strings.TrimSpace(os.Getenv("FB_CHOWN_ALLOW_ROOT"))
	return strings.EqualFold(raw, "true") || raw == "1" || strings.EqualFold(raw, "yes")
}

func resolveChownWorkerEnabled(v *viper.Viper) bool {
	if v.IsSet("chownWorker") {
		return v.GetBool("chownWorker")
	}
	raw := strings.TrimSpace(os.Getenv("FB_CHOWN_WORKER"))
	if raw == "" {
		return true
	}
	return !(strings.EqualFold(raw, "false") || raw == "0" || strings.EqualFold(raw, "no"))
}
