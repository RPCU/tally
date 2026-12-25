{
  pkgs,
  ...
}:
{
  packages = with pkgs; [
    go
    gofumpt
    golines
  ];

  # Made-up bills, no login, nothing sent: `go run .` then http://127.0.0.1:8080
  env.TALLY_DEMO = "true";
}
