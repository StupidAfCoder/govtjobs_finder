build:
	go mod tidy
	CGO_ENABLED=1 go build -o govjob-tracker .

install: build
	install -Dm755 govjob-tracker $(HOME)/.local/bin/govjob-tracker
	test -f $(HOME)/.config/govjob-tracker/config.yaml || install -Dm644 config.yaml $(HOME)/.config/govjob-tracker/config.yaml

timer:
	install -Dm644 deploy/govjob-tracker.service $(HOME)/.config/systemd/user/govjob-tracker.service
	install -Dm644 deploy/govjob-tracker.timer $(HOME)/.config/systemd/user/govjob-tracker.timer
	systemctl --user daemon-reload
	systemctl --user enable --now govjob-tracker.timer
