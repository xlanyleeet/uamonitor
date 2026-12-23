# Результати перевірки — 27 жовтня 2026

Робоча копія: `C:\Users\xlanyleeet\Documents\GitHub\uamonitor-go`.
Оригінал: `C:\Users\xlanyleeet\Documents\GitHub\uamonitor` — вихідний код і наявні зміни залишено без змін цього етапу.
Копія має власний `.git` та збережену історію. Коміти й push не виконувалися.

## Реалізовано

- Новий Go backend: стандартний net/http, pgx, PostgreSQL; старий backend збережено для порівняння.
- Сумісні чотири GET API, перевірка ID, 400/404/503 без витоку внутрішніх помилок.
- Версійована початкова міграція, індекси, транзакційний імпорт каталогу з явними ID.
- Опитування Minecraft Java з SRV/DNS, timeout, лімітами пакетів, забороною приватних адрес і dial на вже перевірену IP.
- Пул опитування, PostgreSQL advisory lock, транзакційний запис результату, відсутність помилкового offline при збої БД.
- Одна SQL-вибірка графіків, кеш, rate limit, retention зі збереженням останнього спостереження.
- Docker stack: PostgreSQL → migrate → backend → frontend → nginx; БД має named volume, назовні відкрито лише `127.0.0.1:9013`.
- Оновлення до Go 1.26.10, SvelteKit 3.1, Svelte 5, Node 24; npm lockfile для frontend замість активного pnpm workspace.
- Два bulk API-запити на головній, правильні URL API та embed, nullable типи, unknown/stale стани, безпечні посилання.
- Легкий SVG-графік замість Highcharts, очищення таймерів, keyed cards, реактивні описи/дані, доступна кнопка закриття dialog.
- Актуальний DOMPurify і обмежений список HTML; описи не вставляються як raw HTML під час SSR.
- CI, інструкції запуску, імпорту, backup/restore, локальні smoke та persistence scripts.

## Фактично виконані перевірки

| Перевірка | Результат |
|---|---|
| Go unit tests | PASS: ID/404, cache, rate limit, proxy trust, IPv4/IPv6 policy, Minecraft response, malformed/oversized packet |
| Go vet | PASS |
| Go race + PostgreSQL integration у Docker | PASS: міграції двічі, каталог, ping локального Minecraft fixture, запис статусів, retention, transaction rollback, distributed lock |
| Govulncheck під Go 1.26.10 | `No vulnerabilities found` |
| Frontend check | 0 errors, 0 warnings |
| Frontend production build | PASS локально під Node 24 та в Docker |
| Frontend SSR regression test | PASS: два bulk-запити, заповнені картки, embed, 400/404/503, відсутність raw description HTML у SSR |
| npm audit активного frontend | 0 vulnerabilities; production dependencies у runtime також 0 |
| Docker build | PASS: Go API і Node frontend; runtime users `10001:10001` та `node` |
| HTTP головної, about, API | PASS через nginx на порту 9013 |
| Заповнений API та embed | PASS із тимчасовим службовим записом |
| Перезапуск PostgreSQL | PASS: службовий сервер, кількість статусів і onlineCount збереглися |
| Очищення тестового запису | PASS: службовий запис видалено; реальний каталог порожній |

Початковий локальний Go 1.26.4 та x/text мали advisory; їх оновлено перед фінальною збіркою. Системний Go/Node не замінювалися: використано автоматичний Go toolchain, ізольований Node 24 та Docker.

## Поточний стан і межі перевірки

Сайт запущено: http://127.0.0.1:9013. Контейнери PostgreSQL/backend/frontend здорові, migrate успішно завершився. Збережено випадковий пароль локальної БД у ігнорованому `.env`.

Реальні сервери треба додати через JSON-імпорт з README. Сторонні Minecraft-сервери для тестів не опитувалися: протокол та worker перевірено на локальному fixture. Переносу старої історії SQLite немає, оскільки у початковій БД не було очікуваної таблиці Server; вихідні файли збережені.

Не проводили навантажувальний тест, публічне VPS-розгортання, перевірку зовнішнього TLS або повний браузерний XSS-пентест. HTML sanitizer перевірений за версією та обмеженнями коду; SSR-тест не замінює тестування всіх browser payloads. Backup/restore-команди описано, але відновлення дампа в окрему БД в межах цього запуску не виконувалося.

Нуль у dependency audit стосується нового активного Go/backend та frontend на момент перевірки. Історичні npm/Prisma залежності в архівній папці `backend/` лишаються застарілими й не запускаються новим Compose.
# Перевірка заявок і Discord-модерації · 2026-10-27

Реліз `2026.10.27`: експортовано й повторно завантажено чотири Linux/amd64 образи. Production Compose з `deploy/release` запущено окремим проєктом `gradient-monitor-release-test` на порту 19013 та окремій порожній БД; міграції, nginx -t, healthchecks і smoke пройдено. Через host gateway заголовок X-Real-IP коректно змінює адресу клієнта в proxy (перевірено на службовій адресі 198.51.100.7). Тестовий stack і його тимчасовий volume видалено; основний локальний stack повторно пройшов smoke. Архів із образами, Compose, прикладом середовища та інструкцією: `dist/gradient-monitor-2026.10.27-linux-amd64.tar.gz`; розмір 198.5 MiB. SHA256 збережено поруч. До архіву не включені `.env`, webhook або дані БД.

Оновлення після надання webhook: секрет записано лише в ігнорований `.env`, backend перезапущено, nginx reload виконано. `/api/applications/config` тепер повертає `enabled:true`. Службова заявка з адресою `webhook-check.example.org` пройшла реальний POST форми (201), Discord підтвердив доставку з першої спроби (`attempts=1`, `notified_at` заповнено). Тестову заявку закрито як відхилену з причиною «Тест інтеграції завершено»; сервер до каталогу не додавався. Smoke повторно passed, у каталозі 1 сервер. Публічний HTTPS endpoint `monitoring.gradient-mc.com` із середовища перевірки недоступний; DNS/TLS/deployment ще потребують налаштування, тому переходи кнопками через публічний домен наживо не підтверджені.

- Go unit + PostgreSQL integration + race detector: пройдено. Тестова схема видалена після завершення.
- Перевірено: валідація, Origin, повтор запиту без дублювання, зміна даних із використаним ключем, дубль адреси, повтор доставки після HTTP 500, правильні Discord link-components та вимкнені mentions.
- Перевірено: GET не додає сервер, неправильний токен відхиляється, POST без CSRF cookie відхиляється, схвалення одноразове, відмова зберігає причину й не публікує сервер, четверта заявка за годину обмежується.
- Frontend: svelte-check — 0 помилок і попереджень; build і 4 тести пройдено.
- Compose: міграція 002 застосована; backend/frontend/db healthy; nginx configuration test та reload успішні. Smoke: passed, 1 реальний сервер Ґрадієнт.
- Через proxy `/api/applications/config` повертає `enabled:false` без webhook; `/moderation/missing` повертає 404 та `Cache-Control: no-store`.
- Сторінку `/add-server` відкрито й візуально перевірено в браузері. Чесно показує, що приймання ще не підключено.
- На початковому етапі перевірки webhook ще не був наданий; реальна доставка перевірена окремо в оновленні вище. Публічний DNS/TLS у межах цієї зміни не налаштовували.

