# Worky Mobile · React Native + Expo

갤럭시와 iPhone은 [하나의 Expo 앱](expo/README.md)을 사용한다. 앱 진입점은 [expo/index.ts](expo/index.ts)다. 화면과 입력은 React Native로 구현하고, PC 통신과 기기 키 저장, 알림, 위젯은 [WorkyBridge](expo/modules/worky)에서 담당한다. PC 브리지는 [server](server)에 있다.

## 갤럭시와 iPhone 연결

1. [빌드 안내](expo/README.md)에 따라 폰에 Worky 전용 앱을 설치한다. PC와 폰을 같은 사설 네트워크에 연결한다. Expo Go에서는 PC에 등록할 수 없다.
2. Windows 개발 빌드는 `Start-Worky-Desktop.cmd`를 실행한다. 이 저장소에서 빌드한 workyd가 없으면 아래 빌드 절차를 먼저 진행한다. 실행기는 기존 데몬을 재사용하고, 없으면 시작한다. 데스크톱을 닫아도 workyd는 기존 터미널을 위해 남는다. 이미 workyd를 쓰는 환경에서는 새 데스크톱 앱을 바로 열어도 된다.
3. Worky에 로컬 Git 프로젝트를 추가하고 사이드바 아래 휴대폰 아이콘 또는 **+ → 모바일 연결**을 연다. 프로젝트를 선택하고 스위치를 켠다. 앱이 직접 브리지를 실행한다. 같은 네트워크에서 PC의 TCP 7464에 접근할 수 있어야 한다. 공유기에서 이 포트를 인터넷에 열지 않는다.
4. **기기 추가 · QR 코드 표시**를 누르고 모바일 앱의 **QR 코드 스캔**으로 읽는다. 카메라를 쓸 수 없으면 **연결 링크 복사** 후 휴대폰에서 **연결 링크 붙여넣기**를 선택한다. 링크는 5분간 한 번만 유효하며 새로 발급하거나 폐기하면 기존 링크는 무효다. 링크와 QR을 다른 사람에게 공유하지 않는다.
5. 이후에는 두 앱을 열면 다시 연결된다. PC가 절전 또는 종료 상태이거나 Worky를 닫으면 연결이 끊긴다. 데스크톱의 모바일 연결 스위치를 끄면 서비스가 중지되며 진행 중인 모바일 작업이 중단될 수 있다. 기기 등록은 유지된다. 등록된 기기의 **해제 → 권한 해제**를 누르면 해당 기기의 후속 요청을 거부한다. 이미 시작한 명령은 별도로 중지한다.
6. 휴대폰의 설정에서 직접 연결 또는 Relay 상태를 확인한다. 폰은 한 대의 PC를 저장한다. PC가 바뀌면 기존 연결을 해제하고 다시 등록한다. 연결할 수 없는 상태에서 휴대폰만 초기화했다면 PC에서도 기기 권한을 해제한다.

**등록된 기기는 PC 사용자 권한으로 명령을 실행할 수 있다.** 프로젝트 선택은 접근 권한 격리가 아니다. 브리지는 PC별 TLS 인증서를 사용하며 폰이 등록할 때 받은 인증서 지문을 검사한다. PC의 `~/.worky-mobile/desktop`에는 인증서 개인 키, Relay 설정과 등록 키, 기기 토큰의 해시, 프로젝트별 대화 기록이 저장된다. 이 폴더를 공유하지 않는다. Android는 Keystore로 보호한 키로 인증 토큰을 암호화하고 iPhone은 Keychain에 저장한다. 인증서가 만료되거나 PC를 다시 설치하면 새 인증서로 기기를 재등록해야 한다. 미전송 초안과 대기열은 브리지 재시작 시 사라진다.

![데스크톱에서 QR 발급과 등록 기기 관리](docs/desktop-pairing.png)

## 외부 네트워크에서 연결

같은 LAN에서는 별도 서버가 필요 없다. 폰과 PC가 같은 Tailscale 네트워크에 있으면 QR에 포함된 사설 IPv4 경로도 시도한다. 공유 Relay 서비스는 포함하지 않는다. 직접 운영하려면 [Relay 설치 문서](./RELAY.ko.md)를 따른다. 연결 정보는 동기화할 때 갱신된다. PC 주소가 바뀌고 저장한 모든 경로가 끊겼다면 같은 네트워크에서 다시 등록한다.

## USB 및 HTTPS 개발 모드

`Start-Worky-Mobile.cmd`는 별도 루프백 서버를 여는 개발 도구다. USB 디버깅을 승인한 기기 한 대에서 2번을 선택하면 `adb reverse tcp:7463 tcp:7463`을 사용한다. 폰의 **직접 연결 · 고급 설정**에서 기본 주소와 PC에 표시된 코드를 입력한다. 1번은 루프백 API나 직접 구성한 사설 HTTPS 프록시에 사용한다. 이 개발 모드의 등록은 서버 재시작 때 만료되고 PC 콘솔에서 `revoke`로 모두 취소할 수 있다. QR 모드와 등록 및 대화 기록을 공유하지 않는다.

## 어디서 무엇을 할 수 있나

- PC의 **기기 추가** 또는 **이 컴퓨터에 연결**에서 휴대폰용 QR 코드를 열 수 있다. PC 간 연결 링크와 휴대폰용 QR은 등록 권한과 전송 방식이 다르다.
- 상단 제목으로 대화를 전환한다. 목록은 검색, 즐겨찾기, 미확인 표시, 프로젝트 묶기와 상태 필터를 제공한다. 연결된 PC 정보는 설정에 둔다.
- PC에서 지원하는 Codex와 Claude는 **PC와 공유** 또는 **모바일 전용**으로 시작할 수 있다. 공유 대화는 PC 에이전트가 제공하는 모델, 생각 수준, 사진 첨부, 즉시 지시 및 승인 기능만 표시하거나 활성화한다. 터미널에 작성 중인 입력이 있으면 먼저 PC 또는 터미널에서 확인한다.
- 모바일 전용 대화에서 작업 중 모델과 생각 수준을 바꿔 다음 요청을 예약할 수 있다. 즉시 지시는 현재 실행 설정을 유지한다. 사용 한도 오류를 감지하면 남은 예약을 보류한다. 한도 회복 후 직접 재개하거나 취소한다. 그 외 실패나 중지 시 남은 예약을 취소한다. 보류한 요청은 브리지 종료 시 사라진다.
- 응답이 끊기면 같은 화면에서 초안을 그대로 다시 전송할 수 있다. 모바일 전용 대화에서 PC는 최근 64건의 접수 ID를 기억해 같은 요청을 중복 실행하지 않는다. 앱을 새로 열거나 초안 내용을 바꾼 경우에는 대화와 예약 목록에서 접수 여부를 먼저 확인한다.
- PC 브리지를 다시 시작하면 대기 중이던 예약은 자동으로 실행되지 않는다. 중단 안내가 보이면 마지막 작업의 결과와 변경 파일을 확인한 뒤 필요한 요청만 다시 보낸다.
- `+`로 사진 한 장, 파일 경로 또는 코드 한 줄을 추가한다. 마이크는 시스템 음성 입력을 호출해 초안에 삽입한다. 전송은 별도 버튼이다. `/`로 파일, 변경, 모델, 생각 수준, 터미널, 새 대화, 리뷰 메뉴를 연다.
- **전체 변경 검토**는 HEAD와 현재 디스크를 비교한다. 다른 세션이 편집한 파일도 보인다. 신규 파일은 ‘신규’로 표시하며, 텍스트 미리보기는 512 KB까지다. 보고 있는 워크트리의 변경을 감지하면 목록과 열린 비교 화면을 갱신한다. 파일 내용이 바뀌면 기존 줄 선택을 해제한다. 외부 편집은 감지까지 약 15초가 걸릴 수 있다.
- **프로젝트 → 워크트리 → Git** 또는 대화의 **작업 메뉴 → Git**에서 작업 폴더와 스테이지의 변경을 따로 검토한다. 파일을 열어 추가하거나 제외한 뒤 메시지를 쓰고 커밋한다. 커밋에는 PC에서 미리 스테이지한 파일도 포함된다. **변경 버리기**는 확인 후 스테이지하지 않은 변경을 버리며 새 파일은 삭제한다. 바이너리와 일부만 표시된 패치는 PC에서 처리한다.
- **브랜치**에서 로컬과 원격 브랜치를 조회한다. 작업 폴더가 깨끗할 때 다른 워크트리에서 사용하지 않는 로컬 브랜치로 전환할 수 있다. Fetch는 원격 정보를 갱신하고 Pull은 빨리 감기만 허용한다. Push는 강제 푸시를 사용하지 않는다. 원격 인증과 커밋 훅은 PC의 Git 설정을 따른다. 작업 도중 연결을 잃으면 재시도 전에 PC 상태를 확인한다.
- 대화 본문에서 Markdown과 코드 블록, 도구 기록을 읽고 코드를 복사한다. PC가 제공하는 경우 진행 상태, 남은 컨텍스트, 하위 에이전트의 작업도 확인할 수 있다. 공유 대화에는 최근 120단계까지 표시한다. 긴 출력과 과거 기록은 PC에서 확인한다.
- 등록한 워크트리의 PC 대화를 열어 **이어가기**를 누르면 저장된 대화를 재개한다. 절전 중인 대화는 화면을 열면 자동으로 깨운다. 대화 기록이나 직접 답변을 지원하지 않는 세션은 **PC 터미널 열기**로 연결한다. 터미널은 ANSI 색상과 글꼴 효과를 표시한다. 마우스 조작과 이동식 커서는 지원하지 않는다.
- 설정에서 PC 계정과 사용량을 확인한다. 저장된 Claude 공유 대화의 작업 메뉴에서 다른 Claude 계정으로 전환할 수 있다. Codex는 대화를 시작한 계정에서만 이어갈 수 있다. PC가 강제 전환을 요구하면 PC에서 내용을 확인한다.
- 프로젝트의 **팀 및 병렬 작업**에서 PC에 연결된 팀의 할 일을 등록하고 담당 지정, 완료, 다시 열기, 댓글을 처리한다. 병렬 작업은 PC에서 시작한다. 휴대폰에서는 결과와 변경 파일 확인, 질문 답변, 검증된 커밋 승인·반려와 실패한 작업 재시도가 가능하다. 계정, 팀, 병렬 작업은 PC가 해당 기능을 제공할 때 표시한다.
- 설정에서 Ink, Charcoal, Black, Paper를 선택한다. 창 폭 800 dp 이상이면 목록과 상세가 함께 열린다. Galaxy Fold 및 DeX는 창 폭을 기준으로 동작한다.
- 알림은 기본 꺼짐이다. 기기에서 알림을 허용하고 설정에서 켜면, 앱이 감지한 실행 중 작업에 한해 Android 포그라운드 서비스가 PC 상태를 5초 간격으로 확인한다. 연결이 반복해서 실패하거나 활성 작업이 없으면 종료한다. 집계 변화 기반이라 짧은 작업이나 동시에 시작·종료되는 작업은 놓칠 수 있다. 위젯은 마지막 집계와 시각을 표시한다. Android 16에서 [실시간 알림 승격](https://developer.android.com/develop/ui/views/notifications/live-update)을 요청한다. One UI의 Now Bar 노출은 기기 판단에 따른다. iPhone은 Live Activity와 위젯을 지원하며 백그라운드 갱신 시점은 iOS가 결정한다.

## 제공자별 범위

| 연결 | 생각 수준 | 진행 중 지시와 승인 |
|---|---|---|
| [Codex App Server](https://developers.openai.com/codex/app-server/) | 설치된 CLI 0.106의 입력 형식과 실제 모델이 공통으로 지원하는 값 | 즉시 지시, 예약, 중지, 승인 및 질문. 허용된 경우 세션 범위 승인 |
| [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/typescript) | SDK 모델 목록의 지원 단계. [모델별 범위](https://code.claude.com/docs/en/model-config)에 따라 다름 | 예약, 중지, 도구 요청별 승인과 거절 |
| [Gemini CLI 0.74.1](https://geminicli.com/docs/cli/acp-mode/) | ACP에서 조절 항목을 제공하지 않으면 모델 기본값 | 예약, 중지, 일회 승인 및 거절. [계정 지원 범위](https://github.com/google-gemini/gemini-cli) 확인 |
| [Antigravity CLI](https://antigravity.google/docs/ide/extensions/acp/) | ACP가 제공하는 모델 및 thought_level 선택지를 적용 | 예약, 중지, 일회 승인 및 거절. PC에 별도 agy 실행 파일과 인증 필요 |

Codex는 PC의 codex CLI, Claude는 선택 의존성인 공식 SDK, Gemini는 선택 의존성인 공식 CLI, Antigravity는 agy CLI를 사용한다. 실행 파일 경로를 지정할 때는 `WORKY_CODEX`, `WORKY_GEMINI`, `WORKY_AGY` 환경 변수에 실행 파일 또는 Node 진입점의 절대 경로를 지정한다. 기존 Antigravity IDE의 실행 명령과 agy는 다르다.

## 빌드 및 테스트

Node 22.19 이상, Git, pnpm을 준비한다. 저장소 루트에서 실행한다. PC 브리지와 Expo 앱은 각각 pnpm과 npm 잠금 파일을 사용한다.

```powershell
pnpm install --frozen-lockfile
pnpm --filter @worky/mobile native:install
pnpm --filter @worky/mobile native:check
pnpm --filter @worky/mobile test
```

`native:check`는 타입 검사, RN 테스트, Android와 iOS용 Hermes 번들 생성을 수행한다. `build`는 번들만 생성한다. Android 기기에서는 `pnpm --filter @worky/mobile native:android`, macOS의 iOS 시뮬레이터에서는 `pnpm --filter @worky/mobile native:ios`로 빌드하고 실행한다. SDK와 서명 설정은 [플랫폼별 빌드 안내](expo/README.md)를 따른다.

### Windows 데스크톱과 터미널

Go 1.26 이상과 데스크톱 빌드 환경이 필요하다. 실제 PTY 테스트를 실행하려면 테스트 전에 workyd를 빌드한다. 데스크톱 빌드 시 Node 실행 파일과 PC 브리지가 리소스로 포함된다. 에이전트 CLI와 Git은 따로 준비한다.

```powershell
pnpm --filter @worky/desktop tauri build --debug --no-bundle
Push-Location daemon
go build -o ../apps/mobile/dist/workyd.exe ./cmd/workyd
Pop-Location
pnpm --filter @worky/mobile test
```

PC에서 브리지만 실행하려면 `node --experimental-strip-types apps/mobile/server/host.mjs .`를 사용한다. 저장소 경로를 여러 개 넘길 수 있다. 따로 실행한 데몬과 통신할 때는 `WORKY_TOKEN_FILE`에 토큰 파일 경로를 지정한다.

### QR 및 HTTPS 통합 검사

JDK 21 이상을 설치하고 `JAVA_HOME`을 설정한다. [ZXing Core 3.5.3](https://repo.maven.apache.org/maven2/com/google/zxing/core/3.5.3/core-3.5.3.jar)을 `apps/mobile/dist/zxing-core-3.5.3.jar`로 저장한 후 `apps/mobile`에서 `node --experimental-strip-types test/phone.mjs`를 실행한다. 검사 스크립트는 JAR의 SHA-256을 확인하고 Expo 모듈의 실제 Java 연결 코드로 QR 해독, 인증서 불일치 거부, 경로 전환 및 HTTPS 등록을 검증한다. 앱의 카메라는 expo-camera를 사용한다.
