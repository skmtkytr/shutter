# shutter

macOS の内蔵 SD スロットから Sony の静止画と動画を SMB 共有へコピーする CLI。
SD のデータは削除しません。

## Mac での導入と初回の取り込み

### 1. インストール

mise が使えるターミナルで、Mac 用のビルド済みバイナリと ExifTool をインストールします。GitHub へのログインもトークンも不要です。

```sh
MISE_USE_VERSIONS_HOST=false mise use -g github:skmtkytr/shutter@0.2.1 exiftool@13.72
```

このコマンドでは配布バージョンを GitHub に直接問い合わせます。環境変数の指定はこのインストールにだけ適用されます。

### 2. Finder で SMB 共有に接続

Finder で ⌘K を押し、`smb://example._smb._tcp.local/share` の `example` をサーバー名、`share` を共有名に置き換えて接続します。パスワードはキーチェーンに保存してください。

### 3. 設定ファイルを作成

次のブロックをまとめてターミナルに貼り付けます。既存の設定ファイルは上書きしません。

```sh
(
umask 077
mkdir -p ~/.config/shutter
config=~/.config/shutter/config.toml
if [ ! -e "$config" ] && [ ! -L "$config" ]; then
  cat > "$config" <<'TOML'
[camera]
models = ["ILCE-7CM2"]

[nas]
url = "smb://example._smb._tcp.local/share"
mountpoint = "/Volumes/share"

[import]
photos = "photos"
videos = "video"
date_format = "20060102"

[behavior]
verify = true
auto_eject = true
notify = true
TOML
fi
)
```

`open -e ~/.config/shutter/config.toml` で開き、`models` をカメラの型番、`url` を Finder で使った URL、`mountpoint` を接続先のパス（通常は `/Volumes/共有名`）に変更して保存します。

### 4. 確認して取り込む

Mac の内蔵スロットに SD カードを挿し、順に実行します。

```sh
shutter doctor
shutter import --dry-run
```

`doctor` で設定・必要なツール・SD カード・SMB 接続を確認し、`--dry-run` でコピーせずに対象ファイルを確認します。問題がなければ、次のどちらかで取り込みます。

- メニューバーからは `shutter menu` を起動し、カメラアイコンから「今すぐ取り込む」を選びます。
- ターミナルから手動で取り込むには `shutter import` を実行します。

自動取り込みは任意です。インストールだけでは有効になりません。手動での動作を確認してから、下の「自動取り込みを有効にする」に進んでください。

`shutter status` で接続状態、`shutter history` で取り込み履歴を確認できます。

## メニューバーから取り込む

`shutter menu` は Dock には表示されません。メニューバーのカメラをクリックすると、確認中・転送中の進捗、完了または保留の理由、直近の取り込み履歴が表示されます。
進捗バーは確認と転送の各工程で処理した件数を示します。転送の処理済み件数にはスキップ分も含みます。

「今すぐ取り込む」は `shutter import` と同じロックを使います。メニューの起動だけでは取り込みは始まりません。
写真・動画のボタンは、接続済みの共有にある保存先を Finder で開きます。
手動取り込み中は終了ボタンが無効になります。

取り込み処理は `~/.config/shutter/progress.json` を一時ファイルからの置き換えで更新します。
カードがないときは前回の結果を残します。`--dry-run` は進捗も履歴も書き込みません。

## 自動取り込みを有効にする（任意）

次の例はログイン中の Mac で、ボリュームのマウント時と5分ごとに `shutter import` を起動します。設定例のままでは、取り込みに成功するとカードを自動で取り出します。初回に macOS がリムーバブルボリュームやネットワークボリュームへのアクセスを求めた場合は、対象を確認してください。

既に同じ用途の LaunchAgent がある場合は追加不要です。次のブロックは zsh で実行します。

```zsh
(
  set -eu
  label=com.skmtkytr.shutter
  plist="$HOME/Library/LaunchAgents/$label.plist"
  mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
  if [[ -e "$plist" || -L "$plist" ]]; then
    echo "既存の設定を確認してください: $plist"
    exit 1
  fi
  bin=$(whence -p mise)
  plutil -create xml1 "$plist"
  plutil -insert Label -string "$label" "$plist"
  plutil -insert ProgramArguments -json '["exec","--","shutter","import"]' "$plist"
  plutil -insert ProgramArguments.0 -string "$bin" "$plist"
  plutil -insert WorkingDirectory -string "$HOME" "$plist"
  plutil -insert EnvironmentVariables -json '{"MISE_AUTO_INSTALL":"false","MISE_EXEC_AUTO_INSTALL":"false"}' "$plist"
  plutil -insert StartOnMount -bool YES "$plist"
  plutil -insert StartInterval -integer 300 "$plist"
  plutil -insert StandardErrorPath -string "$HOME/Library/Logs/shutter.log" "$plist"
  plutil -lint "$plist"
  launchctl bootstrap "gui/$(id -u)" "$plist"
)
```

メニューは別途 `shutter menu` で開きます。取り込み中は SD カードを抜かないでください。保留時はメニューまたは `~/Library/Logs/shutter.log` を確認します。

上の例で作成した自動取り込みを停止するには、取り込みが終了してから次のコマンドを実行します。設定はホームディレクトリに退避します。

```zsh
launchctl bootout "gui/$(id -u)/com.skmtkytr.shutter" &&
  mv -i ~/Library/LaunchAgents/com.skmtkytr.shutter.plist ~/
```

## 取り込みの範囲

DCIM の ARW・JPEG・HEIF と PRIVATE/M4ROOT/CLIP の MP4 を撮影日で分類します。
Sony XML は動画の機種・撮影日時の判定に使います。XML 自体はコピーしません。
機種・日時を確認できない場合はカードを残します。エラーを解消してから再実行してください。

撮影情報は最大64件ずつ読み取ります。以前に写真を DCIM のフォルダ名のまま保存した場合や、動画を動画フォルダ直下に置いた場合も、同名ファイルの SHA-256 が一致すればコピーを省略します。照合中は NAS 上のファイルを読み取るため、大容量のカードでは時間がかかります。

新規ファイルには SD 上の原本の更新日時（mtime）を設定します。macOS の cgo ビルドでは、保存先が対応していれば作成日時（birthtime）も引き継ぎます。
書き込みを閉じてから日時を設定し、再度閉じた後に更新日時をマイクロ秒単位で照合します。`verify = false` でもこの確認は行います。
更新日時を設定・確認できない場合は取り込みを保留し、カードを自動で取り出しません。作成日時だけが保持できない場合は続行します。
保存済みファイルの日時は変更しません。

新しいファイルを書き込んだ日付フォルダにも、コピー元の親フォルダの作成日時（対応時）と更新日時を反映します。同じ日付に複数のフォルダから取り込む場合は、最後に追加したファイルの親フォルダに合わせます。スキップだけの場合は既存の日時を変更しません。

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
