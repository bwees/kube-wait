{
  description = "Wait for Kubernetes resources and stop on the first real problem";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs }:
    let
      forAllSystems = nixpkgs.lib.genAttrs [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.buildGoModule.override { go = pkgs.go_1_27; } {
            pname = "kube-wait";
            version = self.shortRev or "dev";
            src = self;
            vendorHash = "sha256-8wnNnsqPOyyksZXoJ7kmZE7RfkUHp3HRnk2cqyTPRa8=";
            env.CGO_ENABLED = "0";
            meta.mainProgram = "kube-wait";
          };
        }
      );
    };
}
