package format

import "strings"

func set(words string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(words) {
		out[w] = true
	}
	return out
}

// common are words lawyers write with a capital, at the start of a sentence, in a heading
// or as a defined term, that name nobody. A word that is missing here is taken out for
// nothing, which the person sees; a name in here would stay, so no word that is also an
// Indian first name, surname or place belongs here.
var common = set(`
	scc scr ilr air son daughter wife husband father mother
	about above accept accordance according account act action address addressee admission admit advice advocate after against agree agreed agreement all allege alleged also although am an and annexure annex any appeal appellant applicant application apply appoint arbitration arbitrator are article as aside at attached attention attorney authorised authority
	background bail balance bank bare based basis be because been before being below bench best between bill board body both breach brief brought but buyer by
	call case cause certain certificate chairman challenge change charge cheque chief circuit cited civil claim claimant clause client close code commercial commission commissioner committee common company compensation competent complainant complaint compliance conclusion condition conduct confidential consideration consent constitution content contract copy correct cost could counsel court covenant credit criminal cross cure customer
	damages date dated day dear debt decided decision declaration deed default defect defence defendant delay deliver delivered delivery demand denied deponent deposit despite details did director discharge dispute district division do document does draft due during duty duties
	each earlier early effect either else enclosed enclosure end enquiry ensure entire entitled equity error escrow estate even event every evidence exchange execute executed exhibit expert expiry express extent
	fact fail failed failing failure false family fee figure file filed final finally find first flat floor following for force foregoing forthwith forum forward fraud freight from full funds further future
	gave general give given giving goods got government govern governing grant ground guarantee guarantor
	had hand has have he head hearing held hence her here hereafter hereby herein hereinafter hereto high house him his honourable hon how however
	if immediate immediately implied important in include including income indemnify indemnity india indian information injunction inquiry instead instrument insufficient insurance intellectual intent interest interim into introduction invoice is issue issued it item its
	joint judge judgment judicial jurisdiction just
	kind kindly know knowledge known
	labour land landlord last late later law lawful lawyer learned lease least legal lender less lessee lessor let letter liability liabilities liable licence licensee licensor like limited list litigation loan local long loss losses
	made magistrate main make manager managing mandatory matter meaning meanwhile mediation meeting member memo memorandum method minister minutes misc miscellaneous mode month more moreover most mr mrs ms much must mutual my
	name namely national nature necessary need neither net never nevertheless new next no non nor not note nothing notice notwithstanding now nowhere number
	oath object objection obligation of off offer office officer official on once only open opinion opposite or order ordinary original other otherwise our ours out outstanding over own owner
	page paid paragraph para part particulars party parties partner past pay payable payee payer payment penal penalty pending per perhaps period permanent person personal petition petitioner place plaintiff plan please plot point police policy position possible post power practice prayer preamble preliminary premises present president previous price principal prior private procedure proceed proceedings product proof property propose proposed prosecution proved provide provided provision public purchase purchaser purpose pursuant
	quality question quote quoted
	raised rate re ref read receipt receive received recital record recover recovery refer reference referred refund regard regarding registered registrar registry regular rejoinder relating relevant relief relied rely remark remedies remedy reminder rent repair repeat replied reply report represent request requested require required res resolution respect respectfully respective respondent response result return returned review right risk rule
	said sale same satisfied schedule scope seal second secretary section secured security see seek sell seller send senior sent serve served service session set settlement several shall share she short should show sign signatory signature signed since sincerely sir so sole some special specific stage stamp standard state stated statement status statutory stay step still strict subject submit submitted such sufficient suit suitable summary summons sums supplier supplies supply support supreme surety synopsis
	table take taken tax technical tenancy tenant tender term test text than thank that the their them then thence there thereafter therefore therein thereof thereto these they thing third this those though through throughout thus time timely title to today together too total towards trade transfer trial tribunal true truly trust trustee type
	ultimately under undersigned undertake undertaking union unit unless unlike unpaid until up upon urgent us use used
	valid validity value various vendor verification verify verified version versus very via view viz void volume voluntary
	was way we week well went were what whatever when whenever where whereas whereby wherefore wherein whereof wherever whether which while who whole whom whose why will wish with within without witness word work would writ writing written wrong
	year yes yet you your yours yourself faithfully obediently humbly
	acknowledge alternative amended amendment amount analysis annexed answer approval assigned assignment audit authorise
	bankers binding borrower business cancel cancellation caused chamber collateral commenced commencement communication concern concerned confirm confirmed consequence consequently contractual
	deadline debit debtor deducted defective deem deemed definitions demanded department deposited description detailed disclosure dishonour dishonoured dismiss dismissed drawee drawer employee employer employment enforce enforcement escalation exclusive execution existing expenses explained extension
	forfeited formal formation former functional furnish group half heading holder
	illegal imprisonment incidental independent indicated initial injury inspect inspected inspection installation instalment instructed instructions intended intimation invoked
	key language lapse latest lead legally limitation limits lost maintenance majeure mark material maximum merits minimum mistake monthly negotiable negligence nil nominee
	obtain occurred offence omission operational option oral ordered overdue overview partial partly performance performed permission personally placed pleadings pleased possession practical precedent prejudice presented principle priority privileged process profit promise promised prompt proper protection provisional purported
	quantity quarter ready reason reasonable receivables recommended reconsider redressal reduced refusal refuse refused rejected release remain remitted renewal rental replacement reserve reserved residence residential restore retain revenue revised revocation road role
	sample satisfactory scheme search secondary securities segment sequence serial severally shareholder shipment signing simple situation sold source specified spot street structure sub subsequent subsequently substantial succession sue sued suffered suspended tariff tentative terminate terminated termination territorial threatened timeline top transaction transport treatment unable unconditional unlawful upheld urgently vacate variation vehicle visit waive waived waiver warning warranties warranty wholly wilful willing
	one two three four five six seven eight nine ten eleven twelve hundred thousand lakh crore zero fourth fifth sixth
	january february march april may june july august september october november december monday tuesday wednesday thursday friday saturday sunday morning evening noon midnight
	comm cs os sc hc slp wp crl crm arb pet app misc ia cma rfa rsa
	gst pan tan cin ifsc upi neft rtgs imps tds fir ipc crpc cpc bns bnss bsa sebi rbi fema nclt nclat drt mca roc msme emi kyc nda mou loi po usd inr eur gbp gmt ist pm nos vs ie eg etc aadhaar encl cc bcc attn na bc rpad speed courier mail email fax tel phone mobile telephone website rs`)

// statutes are the words that names of Acts are made of.
var statutes = set(`
	the of and for in to indian india central state national bharatiya bharat nyaya nagarik suraksha sakshya
	negotiable instruments contract contracts evidence penal criminal civil procedure sale goods transfer property arbitration conciliation companies company limitation
	specific relief stamp registration consumer protection insolvency bankruptcy commercial courts court information technology income tax services customs excise
	labour industrial disputes factories wages payment gratuity employees employee provident funds insurance employment bonus minimum maternity benefit
	hindu muslim special marriage divorce succession adoption maintenance guardians wards guardianship minority family domestic violence women children child
	motor vehicles environment air water pollution prevention control forest conservation wildlife land acquisition rehabilitation resettlement fair compensation right transparency
	real estate regulation development rent partnership limited liability trade marks copyright patents designs competition securities exchange board foreign management
	money laundering corruption narcotic drugs psychotropic substances juvenile justice care sexual offences scheduled castes tribes atrocities dowry prohibition
	general clauses oaths powers attorney trusts societies cooperative co-operative carriage banking reserve recovery debts due banks financial institutions securitisation reconstruction assets enforcement interest
	public private premises unauthorised occupants eviction municipal corporation electricity telecom telecommunications railways aircraft arms explosives essential commodities food safety standards cosmetics
	digital personal data mediation legal advocates judges high supreme order appellate side original rules rule amendment`)

// endsAlike are names that end like the words of a heading.
var endsAlike = set("lawrence clarence florence terence torrence constance prudence reliance darjeeling fleming manning harding browning golding fielding")

// counts are words whose number says where something stands, and points at nobody.
var counts = set("section sections clause clauses rule rules order article articles para paragraph paragraphs point item sub schedule annexure exhibit page pages chapter part serial sr sl issue ground step question")
