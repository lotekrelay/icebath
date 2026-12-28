{
  description = "icebath: a headless agentic harness and netrunner toolkit for a deep dive beyond the blackwall";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-parts = {
      url = "github:hercules-ci/flake-parts";
      inputs.nixpkgs-lib.follows = "nixpkgs";
    };
    # Source of the server module, locked to the commit go.mod requires (.github/workflows/nix.yml keeps the two in step).
    # Its nix folder holds the service modules, which the server's own tests hold to the units the server installs itself.
    icebath-server = {
      url = "github:lotekrelay/icebath-server";
      flake = false;
    };
  };

  outputs =
    inputs:
    inputs.flake-parts.lib.mkFlake { inherit inputs; } {
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
      # The service modules run inputs.self.packages.<system>.default, which here is the program this repository builds.
      imports = [
        ./nix/packages.nix
        ./nix/overlays.nix
        ./nix/devShell.nix
        (inputs.icebath-server + "/nix/nixosModules.nix")
        (inputs.icebath-server + "/nix/homeManagerModules.nix")
      ];
    };
}
