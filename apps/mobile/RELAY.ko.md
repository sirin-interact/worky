# Worky Relay 운영

이 버전은 PC 한 대당 Relay 인스턴스 한 개를 사용한다. 같은 PC에 등록한 여러 폰이 공유할 수 있다. 설치 대상은 공인 DNS 이름과 그 이름에 유효한 TLS 인증서가 있는 서버다. Node.js 22.19 이상에서 `server/relay.mjs` 하나로 실행한다. 별도 npm 패키지는 필요 없다.

## 서버 준비

서버에서 전용 일반 사용자 계정으로 실행한다. 아래 예시는 Bash다. 인증서 경로를 실제 경로로 변경하고, 등록 키는 처음 한 번만 생성한다. 서비스 관리자를 쓰는 경우 같은 값을 보호된 환경 파일에서 읽도록 설정한다.

```bash
umask 077
node -e "process.stdout.write(require('node:crypto').randomBytes(32).toString('hex'))" > "$HOME/worky-relay.secret"
export WORKY_RELAY_SECRET="$(cat "$HOME/worky-relay.secret")"
export WORKY_RELAY_CERT="/path/to/fullchain.pem"
export WORKY_RELAY_KEY="/path/to/privkey.pem"
node relay.mjs
```

- 서버 TCP 7466은 데스크톱의 아웃바운드 TLS 연결을 받는다. PC는 서버의 인증서와 이름을 확인하고 등록 키로 인증한다. 가능하면 이 포트의 접근 범위를 PC가 사용하는 네트워크로 제한한다.
- 서버 TCP 7465는 휴대폰의 연결을 PC로 전달한다. 이 포트 앞에서 TLS를 종료하거나 HTTP 프록시를 쓰지 않는다. 폰이 등록한 PC의 인증서를 직접 검사한다. Relay는 양 끝의 네트워크 주소, 전송량과 시각을 볼 수 있다.
- 서버에서 연결 수와 요청 빈도를 제한하고 인증서 교체 후 서비스를 재시작한다. 이 구현은 단일 호스트 개발용이며 다중 사용자 서비스나 고가용성 클러스터를 제공하지 않는다.

## PC 설정

Worky **모바일 연결 → 외부 네트워크 · Relay**에 서버 도메인과 등록 키 파일의 64자리 값을 입력한다. 도메인에는 스킴, 포트, 경로를 붙이지 않는다. PC의 모바일 연결을 켜고 **Relay 연결됨**을 확인한다. 갤럭시는 QR을 스캔하거나 이미 등록한 경우 같은 네트워크에서 앱을 한 번 열어 변경된 경로를 받는다. 등록 키는 QR이나 휴대폰에 포함되지 않는다.

휴대폰에서 Wi-Fi를 끄고 설정의 연결 경로가 Relay로 표시되는지 확인한다. 직접 연결이 복구되면 폰은 약 30초 간격으로 로컬 주소를 다시 시도한다. 전송 결과가 불분명한 명령은 자동 재전송하지 않는다. 모바일 연결을 끄거나 Relay를 해제하면 해당 중계 연결을 종료한다.
