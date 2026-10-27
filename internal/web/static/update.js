(function () {
	'use strict';

	var box = document.getElementById('update-status');
	if (!box) {
		return;
	}

	function text(tag, content) {
		var el = document.createElement(tag);
		el.textContent = content;
		return el;
	}

	function show(st) {
		box.replaceChildren();
		if (st.running) {
			box.append(text('p', 'Updating ' + st.done + ' of ' + st.total + ' feeds…'));
			var bar = document.createElement('progress');
			bar.max = st.total || 1;
			bar.value = st.done;
			box.append(bar);
			(st.current || []).forEach(function (url) {
				box.append(text('p', url)).lastChild.className = 'help';
			});
		} else if (st.last_run && st.last_run.indexOf('0001-') !== 0) {
			box.append(text('p', 'Last run ' + new Date(st.last_run).toLocaleString() + ': ' +
				st.done + ' feeds, ' + st.errors + ' errors.'));
		} else {
			box.append(text('p', 'No update has run yet.'));
		}
		window.setTimeout(poll, st.running ? 1000 : 5000);
	}

	function poll() {
		fetch(box.dataset.url, { credentials: 'same-origin' })
			.then(function (r) { return r.json(); })
			.then(show)
			.catch(function () { window.setTimeout(poll, 5000); });
	}

	poll();
})();
