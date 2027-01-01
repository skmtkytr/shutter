# shutter

macOS の内蔵 SD スロットから Sony の静止画と動画を SMB 共有へコピーする CLI。
SD のデータは削除しません。

## 設定と実行

GitHub の非公開リリースを読めるアカウントで gh にログインし、次のコマンドで導入します。

```sh
GITHUB_TOKEN="$(gh auth token)" mise use -g github:skmtkytr/shutter@0.1.0 exiftool@13.72
```

`~/.config/shutter/config.toml` の例です。Finder で共有に一度接続し、認証情報をキーチェーンに保存してください。URL とマウント先は実際の接続に合わせます。

```toml
[camera]
models = ["ILCE-7CM2"]

[nas]
url = "smb://camera._smb._tcp.local/media"
mountpoint = "/Volumes/media"

[import]
photos = "photos"
videos = "video"
date_format = "20060102"

[behavior]
verify = true
auto_eject = true
notify = true
```

- `shutter doctor` で設定、依存コマンド、SD、マウント済み共有を確認します。
- `shutter import --dry-run` はカードから候補を読みます。NAS への接続、書き込み、取り出しは行いません。
- `shutter import` で取り込みます。LaunchAgent からも同じコマンドを呼び出します。
- `shutter status` は現在の接続状態、`shutter history` は取り込み履歴を表示します。

## 取り込みの範囲

DCIM の ARW・JPEG・HEIF と PRIVATE/M4ROOT/CLIP の MP4 を撮影日で分類します。
Sony XML は動画の機種・撮影日時の判定に使います。XML 自体はコピーしません。
機種・日時を確認できない場合はカードを残します。エラーを解消してから再実行してください。

同じ保存先に同じ内容があればスキップし、異なる内容なら SHA-256 をファイル名に追加します。
保存先を変更したり、保存済みファイルを改名した場合は再度コピーされることがあります。
上書き禁止のリネームが使えない SMB ではファイルを排他的に作成し、書き込み後に再照合します。
この場合、書き込み中のファイルも見えます。強制終了や切断時に一時ファイルや不完全なファイルが残る場合があります。
再実行後も既存ファイルは削除されません。カードの初期化前に保存先を確認してください。

## 開発

```sh
mise trust
mise install
mise run check
```

テストは一時ディレクトリを使い、実カードや NAS にアクセスしません。
リリース用タグ vX.Y.Z の push で macOS arm64 と amd64 向けのバイナリとチェックサムを作成します。
