cd ~/code/app
git status
export {{env}}={{key}}
npm run dev
echo {{decoy:hash}}
curl -s https://api.example.com/v1/models -H "Authorization: Bearer {{key}}"
export SAMPLE_TOKEN={{decoy}}
{{env}}={{key}} python eval.py
ls -la
