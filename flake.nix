{
  description = "Weaver - self-hosted task and ticket management";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
  };

  # A dev shell with exactly the toolchain mise.toml pins: `nix develop`, then
  # the usual `make` targets. mise.toml stays the one place a version is set.
  # Go and Node come from the URL and checksum mise.lock records for each
  # platform, so a pin bump plus `mise lock` reaches this shell with no edit
  # here. npm and air have no URL in mise.lock, so their hashes live below,
  # keyed by version: bump either pin and evaluating the shell fails, naming
  # the command that prints the new hash.
  outputs =
    { self, nixpkgs }:
    let
      # Nix system -> the platform key mise.lock writes. No x86_64-darwin:
      # nixpkgs-unstable has dropped it, so Intel Macs install through mise.
      misePlatforms = {
        "x86_64-linux" = "linux-x64";
        "aarch64-linux" = "linux-arm64";
        "aarch64-darwin" = "macos-arm64";
      };
      forAllSystems = nixpkgs.lib.genAttrs (builtins.attrNames misePlatforms);

      pins = (builtins.fromTOML (builtins.readFile ./mise.toml)).tools;
      lock = (builtins.fromTOML (builtins.readFile ./mise.lock)).tools;

      # The single [[tools.<key>]] entry mise.lock holds for a tool, checked
      # against the mise.toml pin, so a pin edited without `mise lock` fails
      # here as it does in scripts/check-toolchain.sh.
      locked =
        key:
        let
          entries = lock.${key} or (throw "flake.nix: mise.lock has no entry for ${key}: run 'mise lock'");
          entry = builtins.head entries;
        in
        if builtins.length entries != 1 then
          throw "flake.nix: mise.lock holds ${toString (builtins.length entries)} entries for ${key}, expected one"
        else if entry.version != pins.${key} then
          throw "flake.nix: mise.lock locks ${key} ${entry.version}, mise.toml pins ${pins.${key}}: run 'mise lock'"
        else
          entry;

      # fetchurl arguments for a tool's download on one platform.
      lockedSource =
        key: system:
        let
          platform = "platforms.${misePlatforms.${system}}";
          p =
            (locked key).${platform}
              or (throw "flake.nix: mise.lock has no ${platform} entry for ${key}: run 'mise lock --platform ${misePlatforms.${system}}'");
          checksum = builtins.match "sha256:([0-9a-f]{64})" p.checksum;
        in
        if checksum == null then
          throw "flake.nix: mise.lock's ${key} checksum for ${platform} is not sha256: ${p.checksum}"
        else
          {
            inherit (p) url;
            sha256 = builtins.head checksum;
          };

      # Hashes for the tools mise installs through a registry rather than a
      # locked URL. Print a missing one with the command in the error.
      npmHashes = {
        "11.15.0" = "sha256-wV7YHZj19MReMPceXc+DriTpr1vrXbix1Yvs6pe6OMw=";
      };
      airHashes = {
        "1.67.4" = {
          src = "sha256-ybTUsSdOCqspqAIE5zzW/QZ0toPj/MnL4d3liOcEqjM=";
          vendor = "sha256-LzIo4Y98BTRkVo6IwovpA851LkMOkYLDxlOoN4OkqSM=";
        };
      };

      npmVersion = (locked "npm:npm").version;
      airVersion = (locked "go:github.com/air-verse/air").version;

      npmHash =
        npmHashes.${npmVersion} or (throw ''
          flake.nix: no hash for npm ${npmVersion} in npmHashes. Print it with
            nix hash convert --hash-algo sha256 --to sri $(nix-prefetch-url https://registry.npmjs.org/npm/-/npm-${npmVersion}.tgz)
        '');
      airHash =
        airHashes.${airVersion} or (throw ''
          flake.nix: no hashes for air ${airVersion} in airHashes. Print src with
            nix hash convert --hash-algo sha256 --to sri $(nix-prefetch-url --unpack https://github.com/air-verse/air/archive/refs/tags/v${airVersion}.tar.gz)
          then set vendor to pkgs.lib.fakeHash and take the hash `nix develop` reports.
        '');
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          inherit (pkgs) lib stdenv;
        in
        {
          # Go's official release, as mise installs it. Its binaries are
          # static, so nothing is patched; fixup is skipped so the GOROOT is
          # byte-for-byte the release. GOROOT is found from the real path of
          # bin/go, which the symlinks resolve to.
          go = stdenv.mkDerivation {
            pname = "go";
            version = (locked "go").version;
            src = pkgs.fetchurl (lockedSource "go" system);
            dontConfigure = true;
            dontBuild = true;
            dontFixup = true;
            installPhase = ''
              mkdir -p $out/share/go $out/bin
              cp -r . $out/share/go
              ln -s $out/share/go/bin/go $out/share/go/bin/gofmt $out/bin/
            '';
          };

          # Node's official release, as mise installs it, without the npm,
          # npx and corepack it bundles: the npm below is the pinned one,
          # which the bundled 10.x would otherwise shadow.
          node = stdenv.mkDerivation {
            pname = "node";
            version = (locked "node").version;
            src = pkgs.fetchurl (lockedSource "node" system);
            nativeBuildInputs = lib.optionals stdenv.hostPlatform.isLinux [ pkgs.autoPatchelfHook ];
            buildInputs = lib.optionals stdenv.hostPlatform.isLinux [ stdenv.cc.cc.lib ];
            dontConfigure = true;
            dontBuild = true;
            installPhase = ''
              mkdir -p $out
              cp -r bin include share $out/
              rm -f $out/bin/npm $out/bin/npx $out/bin/corepack
            '';
          };

          # npm at the mise pin, run by the pinned node.
          npm = stdenv.mkDerivation {
            pname = "npm";
            version = npmVersion;
            src = pkgs.fetchurl {
              url = "https://registry.npmjs.org/npm/-/npm-${npmVersion}.tgz";
              hash = npmHash;
            };
            nativeBuildInputs = [ pkgs.makeWrapper ];
            dontConfigure = true;
            dontBuild = true;
            installPhase = ''
              mkdir -p $out/lib/node_modules/npm $out/bin
              cp -r . $out/lib/node_modules/npm
              makeWrapper ${self.packages.${system}.node}/bin/node $out/bin/npm \
                --add-flags $out/lib/node_modules/npm/bin/npm-cli.js
              makeWrapper ${self.packages.${system}.node}/bin/node $out/bin/npx \
                --add-flags $out/lib/node_modules/npm/bin/npx-cli.js
            '';
          };

          # air at the mise pin. It needs a newer Go than weaver's pin, so it
          # builds with nixpkgs' Go, as `go install` under any Go would.
          air = pkgs.buildGoModule {
            pname = "air";
            version = airVersion;
            src = pkgs.fetchFromGitHub {
              owner = "air-verse";
              repo = "air";
              rev = "v${airVersion}";
              hash = airHash.src;
            };
            vendorHash = airHash.vendor;
            # The root package only, as `go install github.com/air-verse/air`
            # builds; smoke_test/ is a module of its own.
            subPackages = [ "." ];
            # air reads both for its banner, else it reports (devel).
            ldflags = [
              "-s"
              "-w"
              "-X main.airVersion=v${airVersion}"
              "-X main.goVersion=${pkgs.go.version}"
            ];
            doCheck = false;
          };
        }
      );

      devShells = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          tools = self.packages.${system};
        in
        {
          default = pkgs.mkShell {
            # stdenv's C compiler stays in the shell: `go test -race`
            # (make test-api) needs cgo.
            packages = [
              tools.go
              tools.node
              tools.npm
              tools.air
              pkgs.gnumake
              pkgs.openssl # make setup generates secrets with it
            ];
            # Never let a go.mod's directive download another toolchain over
            # the pinned one.
            GOTOOLCHAIN = "local";
            shellHook = ''
              if ! command -v docker >/dev/null 2>&1; then
                echo "weaver: docker is not on PATH; make dev-services, test-e2e and build need it (install it system-wide)" >&2
              fi
            '';
          };
        }
      );

      formatter = forAllSystems (system: nixpkgs.legacyPackages.${system}.nixfmt);
    };
}
