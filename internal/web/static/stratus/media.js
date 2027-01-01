// Tells the system what the player bar is playing (#618), so a lock
// screen, a notification and a headset show the track and can skip it. The
// tags are on the bar's audio, and next and previous press the bar's own
// buttons, so the queue stays the bar's URLs and nothing here knows it. Play,
// pause and the position are the audio element's own and need nothing.
(function () {
  if (!("mediaSession" in navigator) || !window.MediaMetadata) {
    return;
  }
  var session = navigator.mediaSession;

  // By data-media and not by the label, which is in the page's language (#738).
  function handle(action, which) {
    var button = document.querySelector('#player button[data-media="' + which + '"]');
    try {
      // Null takes the control away, so the last track offers no next.
      session.setActionHandler(action, button ? function () { button.click(); } : null);
    } catch (e) {
      // A browser that does not know the action.
    }
  }

  function describe() {
    var audio = document.querySelector("#player audio");
    if (!audio) {
      session.metadata = null;
    } else {
      var tags = audio.dataset;
      session.metadata = new MediaMetadata({
        title: tags.title || "",
        artist: tags.artist || "",
        album: tags.album || "",
        artwork: tags.artwork ? [{ src: tags.artwork }] : [],
      });
    }
    handle("previoustrack", "previous");
    handle("nexttrack", "next");
  }

  describe();
  document.body.addEventListener("htmx:afterSettle", describe);
})();
