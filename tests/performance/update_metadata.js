import http from 'k6/http';
import { check, sleep } from 'k6';

export const options = {
    stages: [
        { duration: '30s', target: 10 },  // ramp up to 10 users within 30 seconds
        { duration: '1m', target: 10 },   // keep 10 users for 1 minute
        { duration: '30s', target: 0 },   // ramp down to 0 within 30 seconds
    ],
    thresholds: {
        http_req_duration: ['p(95)<500'],  // 95% of requests < 500ms
        http_req_failed: ['rate<0.01'],    // failure rate < 1%
    },
};

const BASE_URL = 'http://localhost:9004';
const GROUP_ID = '0e50b6670c79f6f085a4bbf8bb48b7b95cea45231f516bd0473e8083bc15e968';
const ACTOR_PUBKEY = '3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0';

export default function () {
    const url = `${BASE_URL}/v1/groups/${GROUP_ID}/metadata/update`;

    const payload = JSON.stringify({
        versionNumber: {
            memberVer: 1,
            genkeyVer: 1,
            metadataVer: 1,
        },
        name: `load-test-name-${Date.now()}`,
        metadataEncryptPubkey: 'd69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c',
        eventList: [],
    });

    const params = {
        headers: {
            'Content-Type': 'application/json',
            'pubkey': ACTOR_PUBKEY,
            'User-Agent': 'Version/1.8.2 Build/264 OS/ios',
        },
    };

    const res = http.post(url, payload, params);

    check(res, {
        'status is 200': (r) => r.status === 200,
        'response code is 0 or 6407': (r) => {
            const code = r.json('code');
            return code === 0 || code === 6407; // 6407 = version number mismatch (normal in concurrent scenarios)
        },
    });

    sleep(1);
}
