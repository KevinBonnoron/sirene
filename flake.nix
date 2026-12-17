{
  description = "Sirene development environment";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      desktopSystem = "x86_64-linux";
      desktopPkgs = nixpkgs.legacyPackages.${desktopSystem};
      version = "0.0.2";
      desktopAsset = if version == "0.0.2" then "stable-linux-x64-Sirene.tar.zst" else "sirene-desktop-linux-amd64.tar.gz";
      cliHashes = {
        "x86_64-linux" = "sha256-zi9Y8h/2EMIcKmFrHuBbgluHPx/r5TDREPl4YxN6Tmk=";
        "aarch64-linux" = "sha256-71PxAFjZDJOEQrTy614gNqLXVJwx1ALrKDPwlgW7UEQ=";
        "x86_64-darwin" = "sha256-jduW0n3QZOjk9SvuETwjgTcwjDs368MO+FQWQDLAvhQ=";
        "aarch64-darwin" = "sha256-Z2P33cs7zvQZgMaVIZCqqbeXtUy+iLkueizuyYvYeJ8=";
      };
      cliAsset = system: {
        "x86_64-linux"   = "sirene-linux-x64";
        "aarch64-linux"  = "sirene-linux-arm64";
        "x86_64-darwin"  = "sirene-darwin-x64";
        "aarch64-darwin" = "sirene-darwin-arm64";
      }.${system};

      mkCli = system:
        let pkgs = nixpkgs.legacyPackages.${system};
            isLinux = pkgs.stdenv.hostPlatform.isLinux;
        in pkgs.stdenv.mkDerivation {
          pname = "sirene-cli";
          inherit version;

          src = pkgs.fetchurl {
            url = "https://github.com/KevinBonnoron/sirene/releases/download/v${version}/${cliAsset system}";
            hash = cliHashes.${system};
          };

          dontUnpack = true;
          # Bun --compile produces a statically-linked binary on macOS but a
          # dynamically-linked one on Linux. autoPatchelf on Linux only.
          nativeBuildInputs = pkgs.lib.optional isLinux pkgs.autoPatchelfHook;

          installPhase = ''
            runHook preInstall
            install -Dm755 $src $out/bin/sirene
            runHook postInstall
          '';

          meta = with pkgs.lib; {
            description = "Command-line client for Sirene TTS";
            homepage = "https://github.com/KevinBonnoron/sirene";
            license = licenses.mit;
            mainProgram = "sirene";
            platforms = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
          };
        };

      cliSystems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];

      gstPluginPath = desktopPkgs.lib.makeSearchPath "lib/gstreamer-1.0" (with desktopPkgs.gst_all_1; [ gstreamer gst-plugins-base gst-plugins-good ]);
      desktopLibs = with desktopPkgs; [
        webkitgtk_4_1
        gtk3
        glib
        glib-networking
        libsoup_3
        cairo
        pango
        gdk-pixbuf
        atk
        dbus
        libayatana-appindicator
        libx11
        libxcomposite
        libxdamage
        libxext
        libxfixes
        libxrandr
        gst_all_1.gstreamer
        gst_all_1.gst-plugins-base
        gst_all_1.gst-plugins-good
      ];

      desktopPackage = desktopPkgs.stdenv.mkDerivation {
        pname = "sirene";
        inherit version;

        src = desktopPkgs.fetchurl {
          url = "https://github.com/KevinBonnoron/sirene/releases/download/v${version}/${desktopAsset}";
          hash = "sha256-YBwIBJFNITcNQ5LadL93zWVEuHsHRomqu0Q0gswLncA=";
        };

        sourceRoot = ".";

        nativeBuildInputs = with desktopPkgs; [ autoPatchelfHook makeWrapper zstd ];
        buildInputs = desktopLibs ++ (with desktopPkgs; [
          stdenv.cc.cc.lib zlib espeak-ng libsndfile gfortran.cc.lib openblas libxcrypt-legacy
        ]);

        installPhase = ''
          runHook preInstall
          mkdir -p $out/bin
          if [ -f sirene-desktop ]; then
            install -Dm755 sirene-desktop $out/opt/sirene/sirene-desktop
            if [ -d native ]; then
              cp -R native $out/opt/sirene/native
              addAutoPatchelfSearchPath $out/opt/sirene/native/lib
            fi
            install -Dm644 sirene.desktop $out/share/applications/sirene.desktop
            install -Dm644 sirene.png $out/share/icons/hicolor/512x512/apps/sirene.png
            executable=$out/opt/sirene/sirene-desktop
          else
            mkdir -p $out/opt/sirene $out/share/applications
            cp -R Sirene/. $out/opt/sirene/
            install -Dm644 Sirene/Resources/app/Resources/client/sirene.svg $out/share/icons/hicolor/scalable/apps/sirene.svg
            cat > $out/share/applications/sirene.desktop <<EOF
          [Desktop Entry]
          Name=Sirene
          Exec=sirene-desktop
          Icon=sirene
          Type=Application
          Categories=AudioVideo;Audio;
          EOF
            executable=$out/opt/sirene/bin/launcher
          fi
          makeWrapper "$executable" $out/bin/sirene-desktop \
            --set GST_PLUGIN_PATH "${gstPluginPath}"
          runHook postInstall
        '';

        meta = {
          description = "Self-hosted multi-backend text-to-speech platform";
          homepage = "https://github.com/KevinBonnoron/sirene";
          platforms = [ "x86_64-linux" ];
        };
      };

      forEach = systems: f: builtins.listToAttrs (map (s: { name = s; value = f s; }) systems);
    in {
      # Per-system CLI: `nix run github:KevinBonnoron/sirene#cli -- voice list`
      # works on Linux x64/arm64 and macOS x64/arm64.
      packages = forEach cliSystems (system: {
        cli = mkCli system;
      }) // {
        ${desktopSystem} = {
          # Default points at the desktop app on its only supported platform.
          default = desktopPackage;
          desktop = desktopPackage;
          cli = mkCli desktopSystem;
        };
      };

      apps = forEach cliSystems (system: {
        cli = {
          type = "app";
          program = "${(mkCli system)}/bin/sirene";
        };
      });

      devShells.${desktopSystem}.default = desktopPkgs.mkShell {
        packages = with desktopPkgs; [
          # runtime
          bun

          # task runner + Go (server, desktop)
          go-task
          go
          gopls
          watchexec

          # inference
          espeak-ng
          ffmpeg_6-full
          sox
          portaudio
          cmake
          pkg-config
          gcc
          ninja
          rustc
          cargo
          git
          curl
          jq
          patchelf
        ] ++ desktopLibs;

        LD_LIBRARY_PATH = desktopPkgs.lib.makeLibraryPath (desktopLibs ++ [ desktopPkgs.stdenv.cc.cc.lib desktopPkgs.zlib desktopPkgs.ffmpeg_6-full.lib ]);
        GST_PLUGIN_PATH = gstPluginPath;

        shellHook = ''
          echo "Sirene dev environment"

          # Auto-install Node dependencies
          if [ ! -d "$PWD/node_modules" ]; then
            echo "→ Installing Node dependencies..."
            bun install
          fi

        '';
      };
    };
}
