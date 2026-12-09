@echo off
rem Witcher Access: delete every report 90 days after it arrives (run once,
rem after the bucket is made; see ..\DEPLOY.md step 8). The Release Manager
rem runs this, never a build session. It only ADDS a rule: the bucket's own
rem rules (such as the default one that ends unfinished uploads) are kept.
echo The bucket's rules now:
npx wrangler@4 r2 bucket lifecycle list witcher-access-reports
npx wrangler@4 r2 bucket lifecycle add witcher-access-reports delete-reports-after-90-days reports/ --expire-days 90
echo The bucket's rules after:
npx wrangler@4 r2 bucket lifecycle list witcher-access-reports
