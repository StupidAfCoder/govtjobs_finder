# Import from home.nix. Expects the binary from `make install`.
{ pkgs, ... }:
{
  home.packages = [ pkgs.libnotify pkgs.xdg-utils pkgs.geckodriver pkgs.poppler-utils ];

  systemd.user.services.govjob-tracker = {
    Unit = {
      Description = "Check government job notifications";
      StartLimitIntervalSec = "1h";
      StartLimitBurst = 6;
    };
    Service = {
      Type = "oneshot";
      ExecStart = "%h/.local/bin/govjob-tracker sync --daily --browser";
      Environment = "PATH=${pkgs.lib.makeBinPath [ pkgs.libnotify pkgs.geckodriver pkgs.librewolf ]}";
      Restart = "on-failure";
      RestartSec = "5min";
    };
  };

  systemd.user.timers.govjob-tracker = {
    Unit.Description = "Daily government job check";
    Timer = { OnBootSec = 60; OnCalendar = "daily"; Persistent = true; };
    Install.WantedBy = [ "timers.target" ];
  };
}
