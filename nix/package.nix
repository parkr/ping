{
  lib,
  buildGoModule,
  rev ? "dev",
}:

buildGoModule {
  pname = "ping";
  version = rev;

  src = lib.fileset.toSource {
    root = ./..;
    fileset = lib.fileset.difference ./.. (
      lib.fileset.unions [
        ./.
        (./.. + "/.github")
        (./.. + "/flake.nix")
        (lib.fileset.maybeMissing (./.. + "/flake.lock"))
      ]
    );
  };

  # Update with script/update-vendor-hash after changing go.mod / go.sum.
  vendorHash = "sha256-vC0jZHoJzGx04MfTxRQa40CiQJllx11goU1kjJODDcY=";

  # cgo is required by go-sqlite3.
  env.CGO_ENABLED = "1";

  subPackages = [
    "cmd/ping"
    "cmd/ping-healthcheck"
    "cmd/ping-initialize-db"
  ];

  tags = [
    "netgo"
    "osusergo"
    "sqlite_omit_load_extension"
  ];

  doCheck = true;

  # subPackages limits default checkPhase to cmd/*, which have no test files.
  checkPhase = ''
    runHook preCheck
    export GOFLAGS=''${GOFLAGS//-trimpath/}
    buildGoDir test ./...
    runHook postCheck
  '';

  meta = {
    description = "Small analytics ping server";
    homepage = "https://github.com/parkr/ping";
    license = lib.licenses.mit;
    mainProgram = "ping";
  };
}
