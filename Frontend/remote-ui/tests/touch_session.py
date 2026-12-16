"""Run after npm run build. Exercise the production gesture plane against an SDL recorder."""
from pathlib import Path
from playwright.sync_api import sync_playwright

ASSETS = Path(__file__).resolve().parents[2] / 'portal/public/remote/windows'
PAGE = '''<!doctype html><meta name="viewport" content="width=device-width">
<div id="app"></div><input id="optAudio"><input id="optClipboard">
<canvas id="canvas" width="1600" height="900" tabindex="-1" style="cursor:none"></canvas>
<script>
window.log = []
window.oqz = {
  info: { protocol:'rdp', name:'test' }, online:true, state:{ phase:'desktop' },
  sdl(e) {
    if (e.type.startsWith('pointer') || e.type==='wheel')
      log.push([e.type, e.button, e.buttons, e.clientX, e.clientY])
  }
}
localStorage.setItem('openqz.remote.v8.rdp.test', JSON.stringify({mode:'MODE'}))
</script>'''


def check(browser, mode):
    page = browser.new_page(viewport={'width': 800, 'height': 450}, has_touch=True, is_mobile=True)
    page.on('pageerror', lambda error: print(error))
    page.route('**/*', lambda route: route.fulfill(content_type='text/html', body=PAGE.replace('MODE', mode)))
    page.goto('http://localhost/')
    page.add_style_tag(path=ASSETS / 'main.css')
    page.add_script_tag(path=ASSETS / 'client.js', type='module')
    page.wait_for_selector('.gesture-plane', timeout=5000)
    page.evaluate('new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(true))))')
    plane = page.locator('.gesture-plane')
    assert plane.bounding_box() == dict(x=0, y=0, width=800, height=450)
    assert page.evaluate('document.elementFromPoint(400,225).matches(".gesture-plane")')
    cdp = page.context.new_cdp_session(page)

    def send(action, *points):
        cdp.send('Input.dispatchTouchEvent', {
            'type': 'touch' + action,
            'touchPoints': [dict(id=i, x=x, y=y) for i, (x, y) in enumerate(points)],
        })

    def read():
        return page.evaluate('log.splice(0)')

    def buttons(expected):
        events = read()
        clicks = [e[1] for e in events if e[0] == 'pointerdown']
        releases = [e[1] for e in events if e[0] == 'pointerup']
        assert clicks == releases == expected, (expected, events)
        return events

    def drag_events():
        events = buttons([0])
        assert events[-1][:3] == ['pointerup', 0, 0], events
        assert any(e[:3] == ['pointermove', -1, 1] for e in events), events
        assert all(e[0] != 'wheel' for e in events), events

    def tap():
        send('Start', (260, 280))
        send('End')

    tap()
    if mode == 'mouse':
        assert page.locator('.cursor').is_visible()
    send('Start', (262, 282))
    page.wait_for_timeout(190)
    send('Move', (260, 180))
    send('End')
    drag_events()
    tap()
    send('Start', (260, 280))
    send('Move', (140, 280))
    page.wait_for_function('log.some(e => e[0] === "pointermove" && e[2] === 1)', timeout=1000)
    send('Cancel')
    drag_events()
    tap()
    tap()
    buttons([0, 0])
    send('Start', (260, 280))
    page.wait_for_timeout(200)
    buttons([])
    page.wait_for_timeout(360)
    right = buttons([2])
    if mode == 'touch':
        assert abs(right[0][3] - 260) < 1, right
    send('End')
    buttons([])
    send('Start', (260, 280))
    send('Move', (350, 280))
    send('End')
    if mode == 'touch':
        drag_events()
        send('Start', (260, 280))
        page.wait_for_timeout(190)
        send('Move', (260, 120))
        send('End')
        drag_events()
        send('Start', (260, 280))
        send('Move', (260, 120))
        send('End')
        assert any(e[0] == 'wheel' for e in buttons([]))
    else:
        assert any(e[0] == 'pointermove' and e[2] == 0 for e in buttons([]))
        send('Start', (260, 280), (330, 280))
        send('End')
        page.wait_for_timeout(380)
        buttons([2])
        send('Start', (260, 280), (330, 280))
        send('End')
        send('Start', (260, 280), (330, 280))
        send('Move', (310, 285), (380, 285))
        send('End')
        assert any(e[:3] == ['pointermove', -1, 2] for e in buttons([2]))
    tap()
    page.wait_for_timeout(380)
    buttons([0])
    page.mouse.move(430, 200)
    assert plane.evaluate('el => getComputedStyle(el).cursor') == 'default'
    page.evaluate('document.querySelector("#canvas").style.cursor = "text"')
    page.wait_for_function('getComputedStyle(document.querySelector(".gesture-plane")).cursor === "text"')
    page.close()
    print(mode, 'passed')


if __name__ == '__main__':
    with sync_playwright() as p:
        b = p.chromium.launch(channel='msedge', headless=True)
        for m in ('mouse', 'touch'):
            check(b, m)
        b.close()
