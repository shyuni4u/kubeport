# 보안 의존성 예외 (2026-12-29 재검토)

현재 활성 감사 예외는 **0건**이다. `frontend/package.json`에는 `pnpm.auditConfig.ignoreGhsas`가 없다. 아래 날짜별 항목은 이전 예외와 해제 이력이며, 현재 사용하는 Monaco 실제 코드 패치는 감사 예외가 아니다.

## DOMPurify 예외 해제 (2026-11-24)

이슈 #478에서 Monaco 0.57.0이 DOMPurify 3.4.15를 포함해 두 예외를 두었다. 2026-11-24 npm 레지스트리를 다시 확인한 결과 최신 Monaco 0.58.0은 DOMPurify 3.4.17을 포함한다. 배포 tarball의 무결성 값을 npm 메타데이터와 대조하고, `esm/vs/base/browser/dompurify/dompurify.js`의 버전 및 실제 자체 호스팅하는 `min/vs/editor-CG9c2pE-.js`의 `version="3.4.17"`도 확인했다.

이에 Monaco 핀과 `frontend/lib/monaco-cdn.ts`를 0.58.0으로 함께 올리고 `GHSA-cg2g-xh64-v4q7`·`GHSA-mrv2-3pqr-j5jr` 예외를 제거한다. 현재 두 권고는 모두 low이며 수정 버전은 3.4.17이다. 예외 해제는 심각도 하향이 아니라 실제 배포 코드의 패치를 근거로 한다. npm overrides는 사용하지 않는다.

근거: [Monaco 0.58.0 배포 메타데이터](https://registry.npmjs.org/monaco-editor/0.58.0), [GHSA-cg2g-xh64-v4q7](https://github.com/advisories/GHSA-cg2g-xh64-v4q7), [GHSA-mrv2-3pqr-j5jr](https://github.com/advisories/GHSA-mrv2-3pqr-j5jr).

## picomatch 감사 예외 (2026-11-18, 사용자 승인)

대상은 `GHSA-fc5q-39xc-vjpf` 하나다. 2026-11-18 확인 시 npm 최신 picomatch는 4.0.7이고 권고에는 수정 버전이 없다. `next-intl > @parcel/watcher > picomatch` 경로가 production 감사 high 게이트를 막는다.

현재 next-intl 설정은 `createNextIntlPlugin("./i18n/request.ts")`이며 `experimental.extract`를 사용하지 않는다. watcher는 추출 컴파일러에 속하고 추출 설정이 없으면 초기화되지 않는다. 현재 production 빌드의 NFT trace와 `.next/standalone`에 npm picomatch와 @parcel/watcher가 포함되지 않는 것을 확인했다. 추출 기능이 사용하는 ignore 패턴도 고정된 node_modules/.next/.git 경로다.

이는 모든 picomatch 구현이 없거나 취약점이 해결됐다는 뜻이 아니다. Next가 자체 포함한 `next/dist/compiled/picomatch`는 존재한다. 현재 앱은 사용자 지정 glob을 받지 않고 `images.unoptimized=true`이며 remotePatterns도 설정하지 않는다. Next 보안 업데이트도 별도로 적용한다.

사용자가 2026-11-18 명시적으로 승인한 범위에 따라 기존 감사 임계값을 유지하면서 위 GHSA만 일시적으로 제외한다. 수정 버전이 출시되면 잠금 파일을 갱신하고 즉시 예외를 제거한다. 매 의존성 업데이트에서 재검토하며, 추출 기능·사용자 입력 glob·이미지 최적화를 도입하기 전에도 재평가한다. `pnpm build`의 `scripts/verify-runtime-dependencies.mjs`가 실제 빌드 trace에 npm picomatch/Parcel watcher가 없고 이미지 최적화와 원격 패턴이 비활성 상태인지 검사한다. 2026-11-24 재조회에서도 npm 최신 picomatch는 4.0.7이며 이 권고의 수정 버전은 없다. 이 예외 한 건은 유지하고 다음 주간 점검(2026-12-01)에 수정 버전과 유지 필요성을 재검토한다. next-intl 4.15.3의 picomatch 업데이트 안내는 다른 권고에 대한 것으로, 이 권고의 해제를 뜻하지 않는다.

근거: https://github.com/advisories/GHSA-fc5q-39xc-vjpf

## 2026-12-01 주간 재검토

GitHub Advisory API에서 `GHSA-fc5q-39xc-vjpf`는 여전히 `<=4.0.7`, 수정 버전 없음이며 npm 최신 picomatch도 4.0.7이다. next-intl 4.16.2로 갱신해도 이 권고를 해결하는 패치는 없으므로 승인된 예외 한 건을 유지한다. `createNextIntlPlugin("./i18n/request.ts")` 설정과 추출 기능 비활성 상태도 유지하며, 이번 production 빌드는 기존 runtime trace 가드를 36개 trace에서 통과했다. 다음 재검토일은 2026-12-08이다.

이슈 #528의 잠금 파일을 pnpm 10.15.0으로 중복 제거하고 선언된 semver 범위 안에서 갱신했다. 감사 임계값, 기존 GHSA 예외, 고정된 Next/React/Monaco 버전은 변경하지 않았다. `pnpm audit --prod --json`은 0건이며 전체 감사는 3건(high 1, moderate 1, low 1)이다. 남은 high/moderate는 `@openai/apps-sdk-ui@0.2.2`가 정확히 고정한 lodash 4.17.21이고, low는 그 하위 `rehype-katex > katex`다. 이들은 `design:dev`용 SDK의 전이 의존성으로 범위 안 갱신만으로 해결되지 않는다. 같은 날 npm 최신 SDK도 0.2.2이며 lodash 4.17.21 / rehype-katex 7.0.1 고정이 유지되어 수정된 SDK 릴리스는 없다. 업스트림 SDK가 이 핀을 수정하면 갱신하고 감사를 다시 확인한다. 새 감사 예외나 overrides를 추가하지 않았다.

조회 근거: [picomatch 권고](https://github.com/advisories/GHSA-fc5q-39xc-vjpf), [npm 최신 버전](https://registry.npmjs.org/picomatch/latest). 감사 결과는 조회 시점 기준이며 이후 권고에 따라 달라질 수 있다.

## 2026-12-08: DOMPurify 실제 배포 코드 패치 (#537)

npm 최신 Monaco는 여전히 0.58.0이며 DOMPurify 3.4.17을 번들한다. `GHSA-hrxw-jjj6-2g2j`(high, <3.5.0)와 `GHSA-qm7q-q8h9-jg8q`(moderate, <3.4.18)는 새 예외로 제외하지 않는다. 대신 공식 DOMPurify 3.5.1 배포 소스로 Monaco의 실제 sanitizer 구현을 교체한다.

`frontend/patches/monaco-editor@0.58.0.patch`는 ESM sanitizer 파일 전체(및 대응 source map)를 공식 `purify.es.mjs`로 교체한다. 브라우저가 사용하는 `min/vs/editor-CG9c2pE-.js`에서는 기존 sanitizer factory `P9` 전체를 제거하고, 공식 `purify.min.js`를 로컬 CommonJS 객체 안에서 초기화하는 factory로 교체한다. 주변 Monaco 코드와 기본 window 선택은 유지한다. 수정본의 라이선스 주석도 보존한다. 저장된 patch는 pnpm lock의 patch hash로 고정된다.

이에 맞춰 `monaco-editor@0.58.0>dompurify` 해석도 정확히 3.5.1로 맞춘다. 이것은 감사 숫자만 변경하는 override가 아니다. `prepare-monaco.mjs`는 ESM과 실제 AMD chunk의 SHA-256을 `verify-monaco-sanitizer.mjs`로 검사하고, patch 누락/변경 시 복사와 빌드를 거부한다. 회귀 테스트는 두 구현을 lockfile-installed 공식 3.5.1 소스와 byte 단위로 대조하며, 실제 AMD factory를 실행해 중첩 form의 재파싱으로 template expression이 합쳐지는 공개 PoC 및 기본 HTML/XSS 정화를 검증한다.

공식 DOMPurify 3.5.1 tarball integrity: `sha512-9fRTM0QJhaSDzR2y4Ym59AW3J3wvNIsQrFQmDilCsExEA/Daks2t5UXh75tE38PB7v8S2/3+JP1UT89Zo9YvEg==`. 원본 Monaco chunk SHA-256: `bc34aecdb29d5f51297784776a071dc9627c63b91f9e421d0c50d601f038227a`. 수정 chunk SHA-256: `3cbb50808dcb046bff45491ed9bbf8198489b4caf022df38b6832a772a2787b7`.

Monaco가 수정된 sanitizer를 포함한 공식 버전을 출시하면 ESM과 실제 배포 chunk를 확인하고, 이 patch·scope override·고정 hash 가드를 함께 제거하거나 갱신한다. 다음 주간 재검토일은 2026-12-15이다. 이번 `pnpm audit --prod`는 0건이고, 전체 감사는 기존 디자인 SDK의 lodash high/moderate 및 katex low 3건만 남는다. 기존 감사 임계값은 유지한다.

## 2026-12-08: picomatch 재검토

GitHub 권고 API는 `GHSA-fc5q-39xc-vjpf`의 범위를 여전히 `<=4.0.7`, 수정 버전을 없음으로 보고하며 npm 최신도 4.0.7이다. 기존 사용자 승인 예외 한 건만 유지한다. next-intl 4.16.3에서도 추출 설정은 비활성이고 Next 이미지 최적화도 비활성이다. production build의 runtime trace 가드로 경계를 계속 검증하며 다음 재검토일은 2026-12-15이다.

근거: [DOMPurify 3.5.1](https://registry.npmjs.org/dompurify/3.5.1), [high 권고](https://github.com/advisories/GHSA-hrxw-jjj6-2g2j), [moderate 권고](https://github.com/advisories/GHSA-qm7q-q8h9-jg8q), [picomatch 권고](https://github.com/advisories/GHSA-fc5q-39xc-vjpf).

## 2026-12-15 주간 재검토

npm 최신 Monaco는 0.58.0, picomatch는 4.0.7, 디자인 SDK는 0.2.2로 확인했다. `GHSA-fc5q-39xc-vjpf`는 여전히 `<=4.0.7`에 해당하고 수정 버전은 없다. 기존 사용자 승인 picomatch 예외 한 건을 유지하며 새로운 예외는 추가하지 않는다. Monaco의 실제 DOMPurify 3.5.1 ESM/AMD 패치와 복사 전 해시 검증도 유지한다. 디자인 SDK는 lodash 4.17.21 고정을 유지하고 있어 수정된 SDK 릴리스가 없다.

이번 잠금 파일은 Next 16.5.1과 next-intl 4.17.3을 반영한다. 추출 설정 및 이미지 최적화는 계속 비활성이며 production build의 runtime trace 가드를 적용한다. 감사 임계값은 변경하지 않는다. 이번 production build는 runtime trace 36개를 통과했고, production 감사는 0건, 전체 감사는 기존 SDK의 high 1/moderate 1/low 1건이다. 다음 재검토일은 2026-12-22이다.

## 2026-12-22: picomatch 예외 제거 및 이전 기록 정정

GitHub Advisory API의 `withdrawn_at`은 2026-11-18T15:38:56Z다. 이전 점검은 수정 버전 없음만 확인하고 권고 철회를 놓쳤다. 위 유지 기록은 당시 판단 이력이며 현재 정책이 아니다. `GHSA-fc5q-39xc-vjpf` 감사 예외를 제거한다. runtime trace·추출 비활성·이미지 최적화 가드는 계속 유지한다. npm 최신 Monaco 0.58.0과 SDK 0.2.2는 그대로이며 실제 DOMPurify 3.5.1 패치도 유지한다. 다음 재검토일은 2026-12-29이다.

## 2026-12-29 주간 재검토

Monaco 최신 0.58.0과 디자인 SDK 0.2.2는 그대로다. DOMPurify 3.5.1 실제 코드 패치와 해시 검증을 유지하며, picomatch 권고 철회(2026-11-18T15:38:56Z)에 따라 제거한 예외를 재추가하지 않는다. 다음 검토일은 2027-01-05이다.

검증: 예외 없이 production 감사 0건, 전체 감사 기존 SDK의 high 1/moderate 1/low 1건. 실제 Monaco 패치 및 production runtime trace 36개 검사를 통과했다.
