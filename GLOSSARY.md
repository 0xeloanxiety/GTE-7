# GuessTheElo

A real-time competitive chess-rating estimation game where participants inspect anonymized Chess.com Rapid games and estimate the rating of a designated side.

## Language

### People & Identity

**Account**:
A registered player identity with persistent **Platform Rating** and **Match** history.
_Avoid_: User, Player (when referring to persistent identity)

**Guest**:
An unauthenticated participant in a Party **Room** identified only by an ephemeral display name for that session.
_Avoid_: Anonymous user, Temp player

**Competitor**:
An **Account** or **Guest** actively participating inside a **Room** or **Match**.
_Avoid_: Player, Participant, User

### Gameplay & Structure

**Chess Game**:
An anonymized, finished Chess.com Rapid game between two evenly matched sides (`400–2600`) selected for evaluation.
_Avoid_: Game, Puzzle, Case

**Target Side**:
The designated side (`White` or `Black`) of a **Chess Game** whose rating **Competitors** must estimate in a round.
_Avoid_: Color, Subject

**Room**:
A live multiplayer session container that hosts one **Match** in Rated 1v1 or sequential **Matches** in Party Mode.
_Avoid_: Lobby, Match, Table

**Match**:
A single three-round contest (`100` seconds per round) played inside a **Room**, either as Rated 1v1 or Unrated Party.
_Avoid_: Game, Session, Round

### Ratings & Scoring

**Target Elo**:
The actual Chess.com Rapid rating (`400–2600`) of the **Target Side** in a **Chess Game**, kept hidden from **Competitors** until the round reveals.
_Avoid_: Actual rating, Chess rating, Hidden rating

**Platform Rating**:
An **Account**'s Glicko-2 skill rating on GuessTheElo (starting at `1500` with `RD 350`), updated only by Rated 1v1 **Matches**.
_Avoid_: Elo, Score

**Round Score**:
The Gaussian decay points (`0–1000`) awarded to a **Competitor** for one round based on distance between their guess and the **Target Elo**.
_Avoid_: Round points

**Match Score**:
The sum of a **Competitor**'s three **Round Scores** (`0–3000`) that decides **Match** standings and Rated 1v1 outcomes.
_Avoid_: Total points, Match points

**Title**:
A dynamic rank label awarded to an **Account** once its **Platform Rating** reaches `1800` or higher (`Grind Master`, `Master`, `Senior Master`, `International Master`, `Grandmaster`).
_Avoid_: Tag, Badge, Rank
